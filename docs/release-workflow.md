# Build-First GitHub Release Workflow

本文档定义一种可迁移到其他项目的 GitHub Release 模式：先验证和构建，全部成功后再创建版本 tag 和正式 Release。目标读者是仓库维护者以及负责修改其他仓库的 AI agent。

NotifyRelay 的当前实现位于 [CI workflow](../.github/workflows/ci.yml) 和 [Release workflow](../.github/workflows/release.yml)。它们是本文档的可运行示例，但其他项目仍须按自身构建和发布契约调整。

## 目标与不变量

传统的 `push.tags: v*` 模式先创建 tag，再启动发布。一旦 workflow 本身有错误，修复后的代码不在旧 tag 中，重新运行仍可能使用旧 workflow，维护者只能删除并重建 tag。

新的发布流程必须满足以下不变量：

- CI 在 pull request 和默认分支 push 时运行，不由版本 tag 重复触发。
- Release 通过 `workflow_dispatch` 手动启动，版本号是显式输入。
- 只允许发布默认分支上已经通过 CI 的精确 commit SHA。
- 二进制、容器和其他产物在创建正式 tag 前完成。
- GitHub Release 先以 draft 准备资产，资产完整后才正式发布。
- 已发布版本的 tag 不得删除、移动或复用。
- 临时失败使用 GitHub 的 `Re-run failed jobs`，不创建新 tag。
- 同一时间最多运行一个 Release，避免多个版本竞争 `latest`、major 或 minor 镜像标签。

该模式不能让 GitHub Release 和容器仓库形成跨系统原子事务。容器镜像可能比 GitHub Release 提前短暂可见，但 Git tag 只能在所有构建成功后产生。

## 日常发布操作

维护者按以下顺序发布新版本：

1. 将准备发布的代码合并或推送到默认分支。
2. 等待该 commit 的默认分支 CI 全部成功。
3. 打开 GitHub `Actions`，选择 `Release`，点击 `Run workflow`。
4. 选择默认分支并输入尚未使用的版本号，例如 `v1.2.3`。
5. 运行 workflow；成功后检查 GitHub Release、校验和、容器多平台 manifest 和 attestations。

临时网络、runner、上传或构建失败时，在原 workflow run 中选择 `Re-run failed jobs`。只有 workflow 代码本身需要修改时，才提交修复、等待新的默认分支 CI，并重新启动尚未正式发布的版本。

## 迁移前检查

AI agent 在修改 workflow 前必须从目标仓库确认下列信息，不得直接照搬示例值：

| 项目参数 | NotifyRelay 示例 | 查找位置 |
| --- | --- | --- |
| 默认分支 | `main` | GitHub 设置、现有 workflow |
| CI workflow 文件 | `ci.yml` | `.github/workflows` |
| 版本格式 | `vX.Y.Z` | 现有 tag、安装脚本、包配置 |
| Release 资产 | tarball、`SHA256SUMS` | 现有 Release job |
| 容器仓库 | GHCR | Docker metadata/login 步骤 |
| 支持平台 | `linux/amd64,linux/arm64` | Buildx 配置 |
| 构建版本注入 | version、commit、build time | linker flags、应用元数据 |
| Action 固定策略 | major tag 或 commit SHA | 仓库既有安全规范 |

还必须确认默认分支 CI 当前可以成功。如果 CI 已失败，先修复 CI；Release 不得绕过失败门禁。

## 目标结构

### CI workflow

CI 保持独立，并只负责质量门禁：

```yaml
on:
  pull_request:
  push:
    branches:
      - main
```

CI 应包含项目原有的测试、lint、静态分析、依赖审计和生产构建检查。不要为了缩短 Release 而删除检查；Release 复用 CI 结论，不再重复执行这些检查。

### Release 入口

Release 使用手动版本输入，并将整个仓库的发布串行化：

```yaml
name: Release
run-name: Release ${{ inputs.version }}

on:
  workflow_dispatch:
    inputs:
      version:
        description: Release version (vX.Y.Z)
        required: true
        type: string

concurrency:
  group: release
  cancel-in-progress: false
```

版本输入必须通过 step `env` 传给 shell，不能把不可信输入直接拼入脚本：

```yaml
env:
  VERSION_INPUT: ${{ inputs.version }}
run: |
  set -euo pipefail
  if [[ "$GITHUB_REF" != "refs/heads/main" ]]; then
    echo "Releases must be started from the main branch" >&2
    exit 1
  fi
  if [[ ! "$VERSION_INPUT" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "Expected version vX.Y.Z" >&2
    exit 1
  fi
```

项目支持 prerelease 或不同版本格式时，应替换正则及镜像标签策略，不要悄悄放宽验证。

## 精确 CI 门禁

校验 job 至少需要以下权限和输出：

```yaml
permissions:
  actions: read
  contents: read
outputs:
  version: ${{ steps.version.outputs.version }}
  target_sha: ${{ steps.version.outputs.target_sha }}
  build_time: ${{ steps.version.outputs.build_time }}
```

门禁必须查询与 `github.sha` 完全相同、事件为 `push`、分支为默认分支的 CI run，并要求最新 run 为 `completed/success`。不能只检查分支当前是否绿色，因为默认分支可能已经前进到另一个 commit。

在 `actions/github-script` 中使用稳定的 REST route：

```javascript
const { data } = await github.request(
  "GET /repos/{owner}/{repo}/actions/workflows/{workflow_id}/runs",
  {
    owner: context.repo.owner,
    repo: context.repo.repo,
    workflow_id: "ci.yml",
    head_sha: context.sha,
    event: "push",
    per_page: 100,
  },
);
```

不要使用 `github.rest.actions.listWorkflowRunsForWorkflow`。该生成方法在部分 `github-script`/Octokit 版本中不存在，会导致运行时 `TypeError`。

过滤结果时必须同时检查：

- `run.head_branch` 等于默认分支。
- 最新 run 的 `status` 等于 `completed`。
- 最新 run 的 `conclusion` 等于 `success`。
- 找不到 run、run 尚未完成或 run 失败时立即停止 Release。

发布者应在默认分支 CI 完成后启动 Release，因此 workflow 不需要轮询等待 CI。

## 版本冲突与恢复

构建前通过 GitHub API 检查目标版本：

1. 明确查询 `refs/tags/<version>`，不要直接用 commit API 判断 tag 是否存在，否则可能误匹配同名分支。
2. tag 不存在时正常继续。
3. tag 已存在但指向其他 SHA 时失败。
4. 已存在正式 Release 时失败，不覆盖已发布资产。
5. 同一版本、同一 SHA 的 draft Release 可以复用，以支持失败重试。
6. draft 的 `target_commitish` 与当前 SHA 不一致时失败。

查询大量 Release 时使用 `github.paginate`，不要假设目标一定在 API 第一页。

## 构建与数据流

验证 job 统一产生 `version`、`target_sha` 和 `build_time`。所有下游 job 必须从 `needs.validate.outputs` 读取这些值：

- `actions/checkout` 使用 `ref: target_sha`。
- 二进制内嵌 commit 使用 `target_sha`，不能误用其他 job 的 `GITHUB_SHA` 或分支名。
- 容器 build argument 和 OCI revision label 使用相同 SHA。
- 二进制和容器 job 都 `needs: validate`，从而在验证通过后并行启动。
- 最终 Release job 必须直接包含 `validate` 在 `needs` 中，否则不能读取 validate outputs。

质量检查留在 CI；Release 中只保留生成发布产物所必需的 production build。例如 Go embed 依赖前端静态资源时，Release 仍需执行前端 production build，但不重复 lint 和单元测试。

## 手动版本的容器标签

`workflow_dispatch` 不是 tag 事件，因此 Docker metadata 的 semver 规则必须显式传入 `value`：

```yaml
tags: |
  type=semver,pattern={{raw}},value=${{ needs.validate.outputs.version }}
  type=semver,pattern={{version}},value=${{ needs.validate.outputs.version }}
  type=semver,pattern={{major}}.{{minor}},value=${{ needs.validate.outputs.version }}
  type=semver,pattern={{major}},value=${{ needs.validate.outputs.version }}
  type=raw,value=latest
```

如果项目发布 `0.x`、prerelease 或不希望维护浮动 major/latest 标签，agent 必须按该项目现有策略调整，不能机械复制。

## 最终发布

最终 job 依赖验证、二进制和镜像 job，并拥有 `contents: write`：

```yaml
release:
  needs: [validate, binary, image]
  permissions:
    contents: write
```

使用支持 draft-first 上传的 `softprops/action-gh-release@v3`，显式提供版本和目标 SHA：

```yaml
- name: Create GitHub Release
  uses: softprops/action-gh-release@v3
  with:
    tag_name: ${{ needs.validate.outputs.version }}
    target_commitish: ${{ needs.validate.outputs.target_sha }}
    generate_release_notes: true
    fail_on_unmatched_files: true
    files: |
      path/to/archive
      path/to/SHA256SUMS
```

该 action 会先准备 draft、上传资产，再发布 Release；已有 draft 可以重用。若目标仓库要求 Action 固定到完整 commit SHA，应固定经过验证的 v3 commit，而不是降低到不具备所需恢复语义的旧版本。

## 失败处理

| 失败位置 | 处理方式 |
| --- | --- |
| 版本、分支或 CI 校验失败 | 修复输入或等待 CI，通过后重新 Run workflow |
| 二进制、镜像、网络或 runner 临时失败 | 使用 `Re-run failed jobs` |
| workflow 代码错误，且没有 draft/tag | 修复并合并到默认分支，等待 CI，再以同一版本重新运行 |
| draft 资产上传中断 | 重跑 Release job，复用相同 draft |
| workflow 代码错误且已留下 draft | 确认 draft 未发布且远端 tag 不存在，删除该 draft 后从修复后的默认分支以同一版本重新运行；若 tag 已存在，则保留它并改用新的 patch 版本 |
| 正式 Release 已发布 | 不覆盖、不删 tag；需要代码修复时发布新的 patch 版本 |

不要将“删除远端 tag 后重新使用相同版本号”写入正常 runbook。启用不可变 Release 后，这种操作也可能被平台禁止。

## Agent 实施清单

修改其他项目时，AI agent 必须完成以下步骤：

1. 阅读现有 CI、Release、构建脚本、Dockerfile、版本注入和发布文档。
2. 保留项目既有测试、安全扫描、目标平台、资产名称和验证策略。
3. 将 CI 调整为 PR/默认分支门禁，并避免 tag 重复触发。
4. 将 Release 改为 `workflow_dispatch`，实现版本、默认分支、精确 CI SHA 和冲突校验。
5. 将所有 checkout、构建元数据、镜像标签和 Release tag 绑定到 validate outputs。
6. 保持构建 job 并行，将 tag/Release 创建放到最终 job。
7. 根据项目的 Action 固定策略选择 major 版本或完整 SHA。
8. 更新维护者发布说明，删除要求预先创建 tag 的旧步骤。
9. 运行 workflow 静态检查以及项目原有测试，不得只验证 YAML 能解析。

## 验收标准

- `actionlint` 和仓库格式检查通过。
- 非默认分支、非法版本、缺少 CI、运行中的 CI、失败 CI 均在构建前被拒绝。
- 目标 SHA 与 tag、二进制版本、容器 revision 和 Release 完全一致。
- 人为制造构建失败时，没有正式 Git tag 或 GitHub Release。
- 重跑失败 job 后能够完成同一版本，不需要删除 tag。
- 发布完成后资产、校验和、多平台镜像、镜像标签和 attestations 与迁移前保持等价。
- 对已发布版本再次运行时明确失败，不修改既有 Release。
