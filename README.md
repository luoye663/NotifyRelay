# NotifyRelay

NotifyRelay 是一个自托管的通知中继服务。你的业务只需对接一套统一的 HTTP 接口，消息写入 SQLite 后，由 NotifyRelay 按规则路由、渲染模板、聚合摘要，并异步投递到 Telegram、邮件（SMTP）、钉钉、飞书、企业微信或任意 Webhook。

## 核心能力

- **多通道统一推送**：内置 Telegram、SMTP、钉钉、飞书、企业微信、通用 Webhook 及本地测试用的 Fake 通道；所有通道密钥均加密存储。
- **可视化编排**：在控制台直接配置消息模板（支持自定义变量与实时预览）、路由规则（带草稿测试台）以及高频消息的摘要聚合。
- **可靠异步投递**：SQLite 持久化、幂等去重、自动退避重试、熔断保护、死信队列与一键重放。
- **细粒度权限与安全**：API 令牌支持作用域、通道白名单、独立限流和过期时间；支持全局出站 HTTP 代理和可选的 Cloudflare Turnstile 登录保护。
- **开箱即用**：单二进制内嵌 Web 控制台，提供实时仪表盘、消息与投递追踪、在线 API 调试台和审计日志。

---

## 快速部署

### 方式一：Docker Compose（推荐）

镜像 `ghcr.io/luoye663/notifyrelay` 支持 `linux/amd64` 和 `linux/arm64`，以非 root 用户运行，数据持久化在 `/data`。

1. 下载仓库中的 [`compose.yaml`](compose.yaml) 和 [`.env.example`](.env.example)，生成首次初始化令牌并写入 `.env`：

```bash
setup_token="$(openssl rand -base64 32)"
sed "s|^APP_SETUP_TOKEN=.*$|APP_SETUP_TOKEN=${setup_token}|" .env.example > .env
printf '初始化令牌：%s\n' "$setup_token"
```

> 记下输出的初始化令牌，首次打开控制台创建管理员时需要填写。

2. 启动并检查服务状态：

```bash
docker compose pull
docker compose up -d
curl --fail http://127.0.0.1:8080/readyz
```

Compose 默认将服务监听在宿主机 `127.0.0.1:8080`（供同机反向代理转发），镜像标签默认为 `latest`；生产环境建议在 `.env` 中将 `NOTIFYRELAY_VERSION` 固定为具体版本（如 `1.2.3`）。

常用操作：

```bash
# 查看日志
docker compose logs -f --tail=200 notifyrelay

# 更新版本（修改 .env 中的 NOTIFYRELAY_VERSION 后执行）
docker compose pull && docker compose up -d

# 停止服务（保留 notifyrelay-data 数据卷）
docker compose down
```

### 方式二：Linux 一键脚本（systemd）

适用于 Linux `amd64`。脚本会自动校验 Release 哈希、创建专用用户与目录、生成初始化令牌并启动 systemd 服务：

```bash
curl --fail --proto '=https' --tlsv1.2 \
  https://raw.githubusercontent.com/luoye663/NotifyRelay/main/scripts/install.sh \
  -o install-notifyrelay.sh
sudo sh install-notifyrelay.sh
```

安装指定版本或原地升级（保留现有配置、数据库与主密钥）：

```bash
sudo sh install-notifyrelay.sh --version v1.2.3
```

卸载（默认保留数据，交互确认是否删除；加 `--purge` 彻底清除）：

```bash
curl --fail --proto '=https' --tlsv1.2 \
  https://raw.githubusercontent.com/luoye663/NotifyRelay/main/scripts/uninstall.sh \
  -o uninstall-notifyrelay.sh
sudo sh uninstall-notifyrelay.sh
```

### 其他部署方式

<details>
<summary>使用 <code>docker run</code> 直接启动</summary>

```bash
docker volume create notifyrelay-data
docker run -d \
  --name notifyrelay \
  --restart unless-stopped \
  --read-only \
  --user 65532:65532 \
  --cap-drop ALL \
  --security-opt no-new-privileges:true \
  -p 127.0.0.1:8080:8080 \
  -e APP_BIND=0.0.0.0:8080 \
  -e APP_DATA_DIR=/data \
  -e APP_SETUP_TOKEN='替换为随机令牌' \
  -v notifyrelay-data:/data \
  ghcr.io/luoye663/notifyrelay:latest
```

</details>

<details>
<summary>手动下载二进制并配置 systemd（Linux amd64）</summary>

1. 下载并校验 `notifyd`：

```bash
version=v1.2.3
curl -fLO "https://github.com/luoye663/NotifyRelay/releases/download/${version}/notifyrelay_linux_amd64.tar.gz"
curl -fLO "https://github.com/luoye663/NotifyRelay/releases/download/${version}/SHA256SUMS"
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf notifyrelay_linux_amd64.tar.gz
sudo install -m 0755 notifyd /usr/local/bin/notifyd
notifyd version
```

2. 压缩包内附带 `notifyrelay.service`。创建 `notifyrelay` 系统用户和 `/var/lib/notifyrelay` 目录，将 unit 放入 `/etc/systemd/system/`，并创建权限为 `0640`（属主 `root:notifyrelay`）的 `/etc/notifyrelay/notifyrelay.env`：

```dotenv
APP_BIND=0.0.0.0:8080
APP_DATA_DIR=/var/lib/notifyrelay
APP_LOG_LEVEL=info
APP_LOG_FORMAT=json
APP_TIMEZONE=Asia/Shanghai
APP_SETUP_TOKEN=替换为随机令牌
```

3. 启动并通过 `systemctl status notifyrelay` 和 `curl --fail http://127.0.0.1:8080/readyz` 确认就绪。

</details>

### 反向代理（Nginx）

NotifyRelay 本身不处理 TLS，对外提供服务时放在 HTTPS 反向代理后即可。以下配置已包含静态资源缓存和管理端 SSE 实时事件流优化：

```nginx
server {
    listen 443 ssl http2;
    server_name notify.example.com;

    # ssl_certificate     ...;
    # ssl_certificate_key ...;

    # 1. 带哈希的静态资源：缓存 3 天
    location ^~ /assets/ {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $remote_addr;

        proxy_hide_header Cache-Control;
        add_header Cache-Control "public, max-age=259200, immutable" always;
    }

    # 2. 管理端 SSE 事件流：关闭缓冲，避免代理卡住推送
    location = /api/admin/v1/events {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $remote_addr;

        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
    }

    # 3. 监控指标端点：默认禁止公网访问（如需外部 Prometheus 抓取，可放行指定内网 IP 或配置 APP_METRICS_TOKEN）
    location = /metrics {
        deny all;
    }

    # 4. 页面与 API
    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $remote_addr;
    }
}
```

配置要点：

- 推荐开启 HTTP/2（`listen 443 ssl http2`），管理端 SSE 与常规 API 请求可复用同一连接。
- `Host`、`X-Forwarded-Proto` 和 `X-Forwarded-For` 需按示例透传单值（使用 `$remote_addr` 而非 `$proxy_add_x_forwarded_for`），且仅允许反向代理访问 `8080` 端口；否则同源校验会提示“请求来源不可信”。

---

## 快速上手

服务启动后，按下面几步即可发通第一条通知。

### 1. 初始化管理员

在浏览器打开控制台，创建管理员账号和密码（12–128 位）。若服务监听在非本机地址（Docker 与 systemd 默认均为 `0.0.0.0:8080`），同时填入部署时生成的 `APP_SETUP_TOKEN`。

完成初始化并登录后，从 `.env` 或 `/etc/notifyrelay/notifyrelay.env` 中删掉 `APP_SETUP_TOKEN` 并重启服务即可。

### 2. 创建并测试通知通道

进入 **通知通道 → 新建通道**，选择目标平台并填写配置：

| 提供方 | 必填字段 | 说明 |
| --- | --- | --- |
| Telegram | `bot_token`、`chat_id` | 支持话题 ID、解析模式、静默通知及自定义 API 基址 |
| SMTP | `host`、`port`、`security`、`from_address`、`to` | 支持 TLS、STARTTLS 和明文模式 |
| 钉钉机器人 | `webhook_url` | 可选加签密钥与 @ 提醒 |
| 飞书机器人 | `webhook_url` | 可选签名校验密钥与语言设置 |
| 企业微信机器人 | `webhook_url` | 支持按成员或手机号 @ 提醒 |
| 通用 Webhook | `url`、`method`、`content_type`、`body_template` | 支持自定义请求头、鉴权、HMAC 签名和响应匹配 |
| Fake | `mode` | 本地测试专用，不发起真实网络请求 |

新建通道默认处于禁用状态：先在列表中点 **测试**，去 **投递任务** 确认成功后再 **启用**。

> 出于安全考虑，HTTP 类通道默认禁止访问内网和本机地址。如需推送到内网 Webhook，将环境变量 `APP_ALLOW_PRIVATE_WEBHOOK_TARGETS` 设为 `true`（或在系统设置中开启）。

### 3. 配置消息模板（可选）

进入 **消息模板**。可直接复用内置模板，或点击 **克隆** 自定义。常用字段：

```text
标题模板：{{ .Title }}
正文模板：{{ .Content }}
```

- 在模板里写自定义变量（例如 `{{ .Service }}`）后，编辑器会自动生成对应的配置项与实时预览表单；发消息时通过同名 `metadata` 字段传值（区分大小写）。
- JSON 模板里使用 `{{ json .Service }}` 即可自动完成转义。

### 4. 配置路由规则

进入 **路由规则 → 新建路由**，可视化设置规则即可：

1. **匹配条件**：按「全部满足 / 任一满足 / 均不满足」组合条件，支持按 `route_key`、`level`、`source`、`title`、`content`、`tags` 和 `metadata` 匹配。
2. **投递目标**：选择上一步创建的通道和模板。若想合并高频告警，可将投递模式切换为 **摘要聚合（digest）**，设置聚合窗口与上限，后续可在 **摘要桶** 查看聚合状态。
3. **优先级与测试**：规则按 `priority` 从小到大匹配，开启 `stop_on_match` 后命中即停。保存前可在右侧 **草稿测试台** 实时验证命中效果。

### 5. 创建 API 令牌

进入 **访问令牌** 创建一个令牌：

- 常规业务按路由推送保留 `messages:send` 即可；需要查询自己发出的消息状态时追加 `messages:read:self`。
- 可设置默认路由键（例如 `operations`），调用方即可省略 `route_key`。
- 建议勾选 **无匹配路由时拒绝请求**，方便在联调阶段第一时间发现路由漏配。
- 如需绕过路由直接指定通道，可勾选 `messages:send:direct`（或 `messages:send:routes-and-direct`）并配置允许的通道白名单。

令牌明文只在创建时显示一次，请立即保存。你也可以直接切到该页面的 **API 调用与调试** 标签页在线测试接口。

### 6. 发送消息

所有消息接入接口在写入 SQLite 后都会返回 `202 Accepted`（表示已入库排队，实际投递异步进行）。

**方式 A：标准 JSON 接口（推荐）**

支持完整字段及 `Idempotency-Key` 幂等去重（相同 Key 提交相同内容会安全去重，不同内容返回 `409`）：

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v1/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: alert-api-latency-001' \
  --data '{
    "title": "API 延迟过高",
    "content": "p95 延迟已超过 800ms",
    "content_format": "text",
    "level": "critical",
    "source": "monitoring",
    "route_key": "operations",
    "tags": ["env:prod", "service:api"],
    "metadata": { "service": "api", "region": "cn-east" }
  }'
```

`content` 为必填；`level` 可选 `debug`、`info`、`success`、`warning`、`error`、`critical`（默认 `info`）。

**方式 B：纯文本接口（适合 Shell 脚本与管道）**

使用 `Content-Type: text/plain` 直接把请求体当作正文，免去 JSON 转义；标题、路由键等通过 URL 参数或 `X-Title` / `X-Route-Key` 等请求头传入：

```bash
curl --fail-with-body 'http://127.0.0.1:8080/api/v1/messages?title=deploy-complete&route_key=operations&level=success' \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: text/plain; charset=utf-8' \
  --data-binary $'api-v1 已发布。\n健康检查全部通过。'
```

**方式 C：简化推送接口**

只需要标题、正文和路由键时，可以直接发 URL 表单（Token 可放在表单参数或 `Authorization: Bearer` 请求头）：

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v1/push \
  --data-urlencode 'token=YOUR_TOKEN' \
  --data-urlencode 'title=API 恢复' \
  --data-urlencode 'content=各项指标已恢复正常' \
  --data-urlencode 'route_key=operations'
```

> 也支持 `GET /api/v1/push`（相同 query 参数），适合仅能发 GET 的工具；自动化脚本优先使用 POST，避免 Token 出现在 URL 日志中。

批量推送使用 `POST /api/v1/messages/batch`（单次 1–500 条，需设置 `"atomic": true`）。完整接口定义见 [`api/openapi.yaml`](api/openapi.yaml)。

### 7. 查看投递与处理失败

- **消息记录**：按标题、来源、路由键或状态检索消息，查看关联投递明细。
- **投递任务**：查看每次投递的状态码和错误信息；瞬时网络错误、限流和 5xx 会自动退避重试，也可以手动点 **立即重试**。
- **死信任务**：鉴权失败、参数错误或重试耗尽的任务会进入死信队列；修复通道后可单条或批量 **重放**。
- **策略调整**：重试退避、熔断参数、数据保留周期及出站代理均可在 **系统设置** 中实时修改，无需重启。

---

## 常用运维命令与端点

```bash
notifyd version                                                # 查看版本与 SQLite 信息
notifyd doctor --data-dir /data                                # 检查数据目录、权限与数据库状态
notifyd migrate status --data-dir /data                        # 查看迁移状态
notifyd migrate up --data-dir /data                            # 手动执行数据库迁移
notifyd backup create --data-dir /data --output ./backup.db    # 在线创建 SQLite 备份
notifyd backup verify ./backup.db                              # 校验备份完整性
```

> 备份文件不包含主密钥 `/data/master.key`（用于解密通道密钥），请将主密钥单独安全备份。

内置 HTTP 端点：

- `/healthz`：进程存活检查
- `/readyz`：就绪检查（含 SQLite 读写与存储空间检查）
- `/metrics`：Prometheus 监控指标（公网部署时建议在反向代理限制访问或通过 `APP_METRICS_TOKEN` 开启 Bearer 鉴权）
- `/api/v1`：消息接入接口
- `/api/admin/v1`：管理端接口

---

## 本地开发

环境要求（版本锁定在 `.tool-versions`、`.nvmrc`、`go.mod` 和 `web/package.json`）：

- Go `1.27.5`
- 默认 CGO 构建需要 C 编译器，Linux 静态链接还需要 libc 开发文件（Debian 和 Ubuntu 可安装 `build-essential`）。
- Node.js `24 LTS`
- pnpm `11.5.1`（通过 Corepack 启用）

初始化并启动前后端开发服务：

```bash
make bootstrap   # 检查工具链并安装前端依赖
make run-api     # 启动 Go 后端（默认监听 127.0.0.1:26548，数据目录 ./data）
make run-web     # 启动 Vite 前端开发服务器
```

首次启动会自动在 `./data/master.key` 生成主密钥，打开 Vite 输出的地址即可初始化管理员并体验控制台。

常用开发检查与构建命令：

```bash
make fmt         # 格式化前后端代码
make lint        # Go vet + 前端 lint
make test        # 运行前后端单元测试
make test-race   # Go 竞态检测测试
make check       # 执行全部提交前检查（含前端构建）
make build       # 构建带内嵌前端资源的发布二进制与校验和
```

### SQLite 驱动选择

`make build`、`make run-api`、Docker 镜像和 Linux 发布包默认使用 CGO 原生 SQLite。构建时内嵌 SQLite，启用 FTS5 全文搜索并禁用动态扩展加载。Linux 发布二进制为静态链接，部署机器无需安装 SQLite 或 C 编译器。

```bash
make build                           # 默认 CGO 版
./dist/notifyd version               # 查看 SQLite 版本和实际驱动
make build SQLITE_DRIVER=purego      # 无 C 工具链或跨平台编译时使用
make test-go SQLITE_DRIVER=purego    # 验证纯 Go 后端
```

直接执行 `go build`、`go run` 或 `go test` 时，未指定 `sqlite_fts5` 构建标签或禁用 CGO 都会使用纯 Go 驱动。建议通过 Makefile 构建以保持与发布包一致。

两个驱动使用相同的 SQLite 文件和迁移记录。切换驱动前，备份数据库和 `master.key`，停止原服务，再使用相同的数据目录启动新版本。仅切换驱动无需导出或转换数据。

---

## 延伸文档

- [配置参考](docs/configuration.md) — 环境变量、运行时设置、出站代理与 Turnstile
- [提供方配置](docs/providers.md) — 各通知渠道详细参数与网络策略
- [API 参考](docs/api.md) — 鉴权方式、接入规范与错误码
- [运维参考](docs/operations.md) — 升级、备份恢复、监控指标与磁盘满处理
- [OpenAPI 规范](api/openapi.yaml) — 完整机器可读接口契约
