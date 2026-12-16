# NotifyRelay

NotifyRelay 是一个自托管的通知中继服务。它将应用提交的消息持久化到 SQLite，再根据路由规则异步投递至 Telegram、SMTP、钉钉、飞书、企业微信或通用 Webhook。内置的 Fake 提供方可用于不连接外部服务的本地验证。

主要能力包括：

- 管理员会话与 API 令牌认证，支持令牌权限、通道白名单、限流和过期时间。
- 加密保存通道密钥，支持安全消息模板、路由规则与摘要聚合。
- 消息持久化、幂等提交、异步投递、重试、熔断、死信和重放。
- 管理控制台可查看消息、投递任务、死信、摘要桶、审计日志和系统状态。

## 运行环境

- Go 1.27.x（仓库锁定为 1.27.5）
- Node.js 24 LTS
- 通过 Corepack 使用 pnpm 11.5.1

版本声明位于 `.tool-versions`、`.nvmrc`、`go.mod` 和 `web/package.json`。执行 `make bootstrap` 可检查版本并安装锁定的前端依赖。

## Docker 部署

GitHub Release 会同时发布 `ghcr.io/luoye663/notifyrelay` 镜像。镜像支持 Linux amd64 和 arm64，容器使用非 root 用户运行，运行数据保存在 `/data`。

### Docker Compose

下载仓库中的 [`compose.yaml`](compose.yaml) 和 [`.env.example`](.env.example)，生成首次初始化令牌并自动写入新的 `.env`：

```bash
setup_token="$(openssl rand -base64 32)"
sed "s|^APP_SETUP_TOKEN=.*$|APP_SETUP_TOKEN=${setup_token}|" .env.example > .env
printf '首次初始化令牌：%s\n' "$setup_token"
```

终端输出的值就是初始化页面需要填写的令牌。上述命令会覆盖现有 `.env`，只应在首次安装时执行；已有部署请直接编辑现有配置。然后启动服务：

```bash
docker compose pull
docker compose up -d
docker compose ps
curl --fail http://127.0.0.1:8080/readyz
```

Compose 默认使用 `latest` 镜像并将服务发布到宿主机回环地址的 `8080` 端口，供同机反向代理访问。生产环境建议将 `NOTIFYRELAY_VERSION` 固定为明确版本（例如 `1.2.3`），升级时修改版本后执行：

```bash
docker compose pull
docker compose up -d
```

镜像不提供 TLS。若服务需要通过公网访问，必须在服务前配置 HTTPS 反向代理，并通过监听地址或防火墙确保发布端口只能由该代理访问。NotifyRelay 会采用格式合法的转发协议和客户端地址头，因此不得将后端端口直接暴露到不可信网络。

查看日志与停止服务：

```bash
docker compose logs -f --tail=200 notifyrelay
docker compose down
```

`docker compose down` 不会删除 `notifyrelay-data` 卷。不要使用 `docker compose down -v`，除非已经完成数据库和 `/data/master.key` 的独立备份并确定要永久删除数据。

### Docker Run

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

## 二进制安装

GitHub Release 提供 Linux amd64 的静态 `notifyd`。下载后先验证 SHA-256：

```bash
version=v1.2.3
curl -fLO "https://github.com/luoye663/NotifyRelay/releases/download/${version}/notifyrelay_linux_amd64.tar.gz"
curl -fLO "https://github.com/luoye663/NotifyRelay/releases/download/${version}/SHA256SUMS"
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf notifyrelay_linux_amd64.tar.gz
sudo install -m 0755 notifyd /usr/local/bin/notifyd
notifyd version
```

压缩包还包含生产用的 `notifyrelay.service`。手动部署 systemd 服务时，创建 `notifyrelay` 系统用户和 `/var/lib/notifyrelay` 数据目录，将 unit 安装到 `/etc/systemd/system/`，并在 `/etc/notifyrelay/notifyrelay.env` 中至少配置：

```dotenv
APP_BIND=0.0.0.0:8080
APP_DATA_DIR=/var/lib/notifyrelay
APP_LOG_LEVEL=info
APP_LOG_FORMAT=json
APP_TIMEZONE=Asia/Shanghai
APP_SETUP_TOKEN=替换为随机令牌
```

环境文件应由 `root:notifyrelay` 持有且权限为 `0640`。启用服务后用 `systemctl status notifyrelay` 和 `curl --fail http://127.0.0.1:8080/readyz` 检查状态。首次初始化完成后，从环境文件中删除 `APP_SETUP_TOKEN` 并重启服务。

### 一键安装

安装脚本支持 Linux amd64，会验证 Release 校验和、创建专用用户和目录、生成初始化令牌并启动 systemd 服务：

```bash
curl --fail --proto '=https' --tlsv1.2 \
  https://raw.githubusercontent.com/luoye663/NotifyRelay/main/scripts/install.sh \
  -o install-notifyrelay.sh
sudo sh install-notifyrelay.sh
```

安装明确版本或执行原地升级：

```bash
sudo sh install-notifyrelay.sh --version v1.2.3
```

升级会保留 `/etc/notifyrelay/notifyrelay.env`、数据库和主密钥。卸载脚本默认保留这些数据，并在交互终端中询问是否一并删除：

```bash
curl --fail --proto '=https' --tlsv1.2 \
  https://raw.githubusercontent.com/luoye663/NotifyRelay/main/scripts/uninstall.sh \
  -o uninstall-notifyrelay.sh
sudo sh uninstall-notifyrelay.sh
```

自动化环境中默认同样保留数据。只有明确需要永久删除配置、数据库和主密钥时才使用 `sudo sh uninstall-notifyrelay.sh --purge`；该操作不可恢复。

发布镜像包含 `v1.2.3`、`1.2.3`、`1.2`、`1` 和 `latest` 标签。生产环境应固定精确版本；Release 页提供二进制和容器镜像的构建来源证明。

## 本地体验

以下命令启动后端和前端开发服务器，用于体验管理控制台和消息接口：

```bash
go run ./cmd/notifyd serve --bind 127.0.0.1:8080 --data-dir ./data
NOTIFYRELAY_API_TARGET=http://127.0.0.1:8080 pnpm --dir web dev
```

在浏览器打开 Vite 输出的地址，首次访问时创建管理员账户。服务会在 `data/master.key` 自动生成权限为 `0600` 的主密钥；也可通过 `APP_MASTER_KEY` 提供 Base64 编码的 32 字节密钥。

## 使用教程

### 1. 初始化管理员账户

首次打开控制台时，填写管理员用户名和 12 至 128 个字符的密码。若服务监听在非本机回环地址，初始化页面还会要求填写启动时设置的 `APP_SETUP_TOKEN`。它是仅用于创建首个管理员的安装凭证，不是调用推送接口的 API 令牌。

使用 Nginx 或其他 HTTPS 反向代理时，代理必须保留浏览器访问的 Host，并覆盖原始协议和客户端地址头。以单层 Nginx 代理为例：

```nginx
proxy_set_header Host $http_host;
proxy_set_header X-Forwarded-Proto $scheme;
proxy_set_header X-Forwarded-For $remote_addr;
```

```nginx
server {
    listen 80;
    server_name notify.example.com;

    # 1. 带哈希的静态资源：统一覆盖为 3 天缓存
    location ^~ /assets/ {
        proxy_pass http://127.0.0.1:26548;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        proxy_hide_header Cache-Control;
        add_header Cache-Control "public, max-age=259200, immutable" always;
    }

    # 2. 管理端 SSE 实时事件流：关闭缓冲防止弱网/代理卡住
    location = /api/admin/v1/events {
        proxy_pass http://127.0.0.1:26548;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
    }

    # 3. 其余页面（index.html）与 API：透传上游的 no-cache / no-store
    location / {
        proxy_pass http://127.0.0.1:26548;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

> 如果开启 HTTPS，建议在 Nginx listen 443 ssl http2; 启用 HTTP/2，弱网下 SSE 与 API 复用同一条连接体验会更好。

不要使用 `$proxy_add_x_forwarded_for`，也不要允许客户端绕过 Nginx 直连 NotifyRelay。后端只接受包含单个合法 IP 的 `X-Forwarded-For`；链式、重复或非法值会回退为直接连接地址。`Origin` 仍必须与转发后的协议及 Host 一致，否则初始化或登录会提示“请求来源不可信”。修改代理配置后先执行 `sudo nginx -t`，再重新加载 Nginx。

创建成功后，使用该账户登录控制台，并从环境文件中删除 `APP_SETUP_TOKEN` 后重启服务。

### 2. 创建并验证通知通道

进入左侧的 **通知通道**，点击 **新建通道**，选择提供方并填写页面展示的必填项。密钥类字段只在写入时可见，保存后会加密存储。

| 提供方         | 必填连接信息                                     | 说明                                                      |
| -------------- | ------------------------------------------------ | --------------------------------------------------------- |
| Telegram       | `bot_token`、`chat_id`                           | 支持话题 ID、解析模式和静默通知等选项。                   |
| SMTP           | `host`、`port`、`security`、`from_address`、`to` | 支持 TLS、STARTTLS 或显式明文模式；明文模式不能携带凭据。 |
| 钉钉机器人     | `webhook_url`                                    | 可选签名密钥和 @ 提醒配置。                               |
| 飞书机器人     | `webhook_url`                                    | 可选签名密钥和语言设置。                                  |
| 企业微信机器人 | `webhook_url`                                    | 支持成员和手机号 @ 提醒。                                 |
| 通用 Webhook   | `url`、`method`、`content_type`、`body_template` | 可配置请求头、鉴权、HMAC 签名、响应匹配和超时。           |
| Fake           | `mode`                                           | 确定性的测试通道，不会发起外部网络请求。                  |

保存后的通道默认处于禁用状态。先在通道列表点击 **测试**，再到 **投递任务** 查看测试结果；确认成功后点击 **启用**。未启用的通道不会被工作进程投递。

HTTP 类提供方默认拒绝回环、私有、链路本地和元数据服务地址。该限制是出站安全措施，并非通道配置错误。

### 3. 选择或创建消息模板

进入 **消息模板**。系统内置模板不可直接修改，可以点击 **克隆** 后编辑。新建模板时，提供方类型和格式必须与目标通道兼容；常用模板内容如下：

```text
标题模板：{{ .Title }}
正文模板：{{ .Content }}
```

编辑页面右侧会实时使用示例消息预览最终载荷。确认预览符合目标平台要求后保存并启用模板。

在标题或正文中输入自定义变量（例如 `{{ .Content1 }}`）后，编辑器会自动生成变量类型、必填和默认值配置，并在示例消息表单中增加对应输入项。正式消息通过同名 `metadata` 字段提供变量值，字段名区分大小写：

```json
{
  "title": "数据库延迟过高",
  "content": "告警详情",
  "metadata": {
    "Content1": "p95 延迟超过 800ms"
  }
}
```

JSON 格式模板应使用 `{{ json .Content1 }}`，确保字符串和结构化值被正确转义。

### 4. 创建路由规则

路由规则决定什么消息发往哪个通道与模板。进入 **路由规则**，点击 **新建**，将以下 JSON 中的 `CHANNEL_ID` 和 `TEMPLATE_ID` 替换为实际 ID：

```json
{
  "name": "生产告警",
  "priority": 100,
  "enabled": true,
  "stop_on_match": true,
  "match": {
    "all": [
      { "field": "route_key", "op": "eq", "value": "operations" },
      { "field": "level", "op": "in", "value": ["error", "critical"] }
    ],
    "any": [],
    "none": []
  },
  "targets": [
    {
      "channel_id": "CHANNEL_ID",
      "template_id": "TEMPLATE_ID",
      "enabled": true,
      "delivery_mode": "immediate",
      "delivery_priority": 0,
      "aggregate_max_items": 100,
      "aggregate_overflow": "count_only"
    }
  ]
}
```

已登录控制台时，可在浏览器开发者工具的 Console 执行以下命令获取 ID：

```js
const [channels, templates] = await Promise.all([
  fetch("/api/admin/v1/channels").then((r) => r.json()),
  fetch("/api/admin/v1/templates").then((r) => r.json()),
]);
console.table(
  channels.data.items.map(({ id, name, provider_type }) => ({
    id,
    name,
    provider_type,
  })),
);
console.table(
  templates.data.items.map(({ id, name, provider_type, format }) => ({
    id,
    name,
    provider_type,
    format,
  })),
);
```

规则按 `priority` 从小到大匹配。`stop_on_match: true` 表示命中该规则后不再继续匹配后续规则。保存前可在同一页面的 **测试匹配** 中粘贴消息 JSON 验证结果。

若要把多条消息汇总后发送，将目标的 `delivery_mode` 改为 `digest`，并额外设置 `aggregate_window_ms`（1,000 至 3,600,000）、`aggregate_key_template`、`aggregate_max_items` 和 `aggregate_overflow`。摘要处理状态可在 **摘要桶** 中查看。

### 5. 创建调用方 API 令牌

进入 **访问令牌**，创建一个令牌：

- 对按路由发送的应用，保留 `messages:send`；需要读取自己提交的消息时再添加 `messages:read:self`。
- 可填写默认路由键，例如 `operations`，避免调用方每次重复传递 `route_key`。
- 勾选 **无匹配路由时拒绝请求**，可避免告警因路由配置错误而被静默接受。
- 令牌完整值只显示一次。应立即写入调用方的密钥管理系统，切勿提交到代码仓库或日志。

`messages:send:direct` 允许调用方绕过路由直接指定通道，但必须同时为令牌配置允许的通道 ID。`messages:send:routes-and-direct` 用于同时直接投递和匹配路由的场景。

### 6. 从应用发送消息

使用创建的令牌向消息接口提交 JSON。`202 Accepted` 表示消息已经持久化，并不表示外部平台已经完成投递。

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v1/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: alert-api-latency-20260802-001' \
  --data '{
    "title":"API 延迟过高",
    "content":"p95 延迟已超过 800ms",
    "content_format":"text",
    "level":"critical",
    "source":"monitoring",
    "route_key":"operations",
    "tags":["env:prod","service:api"],
    "metadata":{"service":"api","region":"cn-east"}
  }'
```

消息正文 `content` 为必填项；级别可使用 `debug`、`info`、`success`、`warning`、`error` 或 `critical`。同一幂等键重复提交相同消息是安全的；用同一键提交不同内容会返回 `409`。

#### 简化推送

只需标题、正文和路由键时，可以使用简化推送接口。POST 接受 URL 编码表单，Token 可通过 `token` 参数或 Bearer 请求头提供：

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v1/push \
  --data-urlencode 'token=YOUR_TOKEN' \
  --data-urlencode 'title=API 恢复' \
  --data-urlencode 'content=各项指标已恢复正常' \
  --data-urlencode 'route_key=operations'
```

`GET /api/v1/push` 接受相同的 query 参数。`content` 必填且不能为空，`title` 和 `route_key` 可选；省略路由键时使用令牌默认值。GET 会使 Token 和消息内容出现在 URL、浏览器历史及部分代理日志中，而且 GET/POST 简化接口均不提供幂等键，因此自动化调用优先使用 POST 并谨慎重试。

批量提交使用 `POST /api/v1/messages/batch`，一次包含 1 至 500 条消息，并设置 `atomic: true`。完整字段和响应契约见 [`api/openapi.yaml`](api/openapi.yaml)。

### 7. 确认投递与处理失败

发送消息后，按以下顺序检查：

1. 在 **消息记录** 中按标题、来源、路由键或状态查找消息，并打开详情查看关联投递。
2. 在 **投递任务** 中检查每次尝试的状态、HTTP 状态和错误信息；可对重试中的任务执行 **立即重试**。
3. 无法继续投递的任务会进入 **死信任务**。修复通道或外部服务后，可单条或批量 **重放**。

系统会对瞬时网络错误、限流和部分 5xx 响应进行有界退避重试，并在支持时遵循 `Retry-After`。鉴权失败、无效载荷等永久错误会进入死信，不应依赖自动重试恢复。

重试退避、抖动、HTTP 状态范围、`Retry-After` 上限和熔断参数可在 **系统设置 → 重试与熔断** 中调整；修改仅影响保存后创建的投递。最大尝试次数在通道的 **投递策略** 中配置，也可由路由目标覆盖。停用通道不会接收新普通投递；停用时可取消现有积压，或明确保留并在重新启用后继续发送。

## 服务命令

```bash
go run ./cmd/notifyd version
go run ./cmd/notifyd migrate status --data-dir ./data
go run ./cmd/notifyd migrate up --data-dir ./data
go run ./cmd/notifyd doctor --data-dir ./data
```

服务提供 `/healthz`、基于数据库状态的 `/readyz`、管理接口 `/api/admin/v1`、消息接入接口 `/api/v1` 与 Prometheus 指标 `/metrics`。还提供在线备份相关命令。

## 开发检查

```bash
make bootstrap
make fmt
make lint
make test
make test-race
make web-test
make check
make build
```

## 参考文档

- [配置参考](docs/configuration.md)
- [提供方配置](docs/providers.md)
- [API 参考](docs/api.md)
- [运维参考](docs/operations.md)
