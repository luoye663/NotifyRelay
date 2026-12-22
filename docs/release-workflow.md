# 发布新版本

[返回首页](../README.md) · [本地开发](development.md) · [CI 配置](../.github/workflows/ci.yml) · [发布配置](../.github/workflows/release.yml)

## 发布前检查

1. 将变更合并到 `main`，确认待发布提交的最新一次 `push` CI 成功。CI 检查两种 SQLite 驱动、Go 静态分析与竞态、前端检查与构建、依赖漏洞。
2. 确认仓库允许 Actions 写入 Release 和 GHCR。首次公开时，确认镜像包可供目标用户拉取，检查[私密漏洞报告入口](../SECURITY.md)是否可用。
3. 选择未发布的 `vX.Y.Z` 版本号。工作流检查已有标签和草稿的目标提交。

## 创建 Release

在 GitHub **Actions → Release → Run workflow** 选择 `main`，填写版本号并启动。也可以使用已登录的 GitHub CLI，替换示例版本号。

```bash
gh workflow run release.yml --ref main -f version=v1.2.3
```

工作流校验本次运行的提交 SHA，构建 Linux amd64 静态二进制包和多架构容器。两项构建成功后，发布任务将压缩包与校验文件附加到 GitHub Release，并自动生成版本说明。

| 产物 | 检查项 |
|---|---|
| `notifyrelay_linux_amd64.tar.gz` | 含 `notifyd` 与 `notifyrelay.service`，`notifyd version` 显示目标版本、提交和 CGO 驱动 |
| `SHA256SUMS` | 在下载目录执行 `sha256sum -c SHA256SUMS` |
| `ghcr.io/luoye663/notifyrelay` | 含 `linux/amd64`、`linux/arm64`，检查完整版本、主次版本、主版本及 `latest` 标签 |

发布后从 [Releases](https://github.com/luoye663/NotifyRelay/releases) 下载并校验产物，按[部署指南](deployment.md)启动，检查 `/readyz` 并测试 Fake 通道。

## 失败处理

- CI 未通过时，查看相同 SHA 的最新主分支运行。修复代码后在新提交上重新发起发布。
- 短暂的网络或上传失败可在原运行选择 **Re-run failed jobs**。容器镜像可能已推送，应检查 GHCR 中的版本及 `latest` 标签。
- 已有标签或草稿指向其他提交时，先核实目标版本。已发布的版本使用新版本号修复，保留原标签。
