# 发布新版本

[返回首页](../README.md) · [本地开发](development.md) · [CI 配置](../.github/workflows/ci.yml) · [发布配置](../.github/workflows/release.yml)

## 发布前检查

首次发布前请[生成并配置独立的 ML-DSA-65 发布密钥](web-update.md#发布签名与首次配置)，包括仓库变量 `UPDATE_PUBLIC_KEYS` 和 `release` 环境密钥 `UPDATE_SIGNING_PRIVATE_KEY`。缺少配置或公私钥不匹配会阻止发布。

1. 将变更合并到 `main`，确认待发布提交的最新一次 `push` CI 成功。CI 检查两种 SQLite 驱动、PostgreSQL 16 核心业务和升级恢复、Go 静态分析与竞态、前端检查与构建、依赖漏洞。
2. 确认仓库允许 Actions 写入 Release 和 GHCR。首次公开时，确认镜像包可供目标用户拉取，检查[私密漏洞报告入口](../SECURITY.md)是否可用。
3. 选择未发布的 `vX.Y.Z` 版本号。工作流检查已有标签和草稿的目标提交。

## 创建 Release

在 GitHub **Actions → Release → Run workflow** 选择 `main`，填写版本号，在 **Container image architecture** 选择镜像架构。

| 选项 | 构建平台 | 镜像标签示例 |
|---|---|---|
| `both`（默认） | `linux/amd64` 和 `linux/arm64` | `1.2.3`、`latest` |
| `amd64` | `linux/amd64` | `1.2.3-amd64`、`latest-amd64` |
| `arm64` | `linux/arm64` | `1.2.3-arm64`、`latest-arm64` |

每个平台构建 `standard` 和 `postgres` 两种镜像。后者额外包含 PostgreSQL 16 客户端，标签在架构前加 `-pg16`，例如 `1.2.3-pg16`、`latest-pg16`、`1.2.3-pg16-amd64`。两种镜像的 `notifyd` 都可选择 SQLite 或 PostgreSQL。

单架构发布只更新带架构后缀的镜像标签，保留通用标签。架构选择只影响容器镜像，GitHub Release 的独立安装包始终包含 Linux AMD64 和 ARM64 两种架构。同一版本需要两个架构时，选择 `both` 一次发布。

也可以使用已登录的 GitHub CLI，替换示例版本号和架构。

```bash
gh workflow run release.yml --ref main -f version=v1.2.3 -f architecture=both
```

工作流校验提交 SHA 后，在对应的原生 Runner 上构建镜像。AMD64 使用 `ubuntu-latest`，ARM64 使用 `ubuntu-24.04-arm`，选择 `both` 时两者并行构建。所选镜像全部推送到 GHCR 后，`image` 任务发布镜像清单。安装包和镜像任务均成功后，工作流将压缩包与校验文件附加到 GitHub Release，并自动生成版本说明。

独立安装包通过 Dockerfile 的 `release-binary` 阶段导出 `notifyd`，与镜像共用 `go-build` 编译环境。CGO 静态链接的 C 运行库也会影响 CPU 兼容性。构建时执行 `notifyd version` 核对版本、提交和 SQLite 驱动，并用 `readelf -n` 检查 AMD64 程序的指令集要求为 `x86-64-baseline`。检查失败时应修正构建环境后再发布。

| 产物 | 检查项 |
|---|---|
| `notifyrelay_linux_amd64.tar.gz`、`notifyrelay_linux_arm64.tar.gz` | 含 `notifyd` 及两种角色的 systemd 单元，`notifyd version` 显示目标版本、提交和 CGO 驱动 |
| `SHA256SUMS` | 在下载目录执行 `sha256sum --check --ignore-missing SHA256SUMS` |
| `update.json`、`update.json.sig` | 确认 `schema_version` 为 2、`signature_algorithm` 为 `ML-DSA-65`，核对 `key_ids`、目标版本、提交、两种架构摘要及签名任务结果 |
| `ghcr.io/luoye663/notifyrelay` | 检查完整版本、主次版本、主版本及 `latest` 对应的标签，确认镜像平台与所选架构一致 |

发布后从 [Releases](https://github.com/luoye663/NotifyRelay/releases) 下载并校验产物，按[部署指南](deployment.md)启动，检查 `/readyz` 并测试 Fake 通道。

## 失败处理

- CI 未通过时，查看相同 SHA 的最新主分支运行。修复代码后在新提交上重新发起发布。
- 短暂的网络或上传失败可在原运行选择 **Re-run failed jobs**。容器镜像可能已推送，应检查 GHCR 中对应架构的标签。
- 已有标签或草稿指向其他提交时，先核实目标版本。已发布的版本使用新版本号修复，保留原标签。
