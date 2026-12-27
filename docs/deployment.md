# 部署指南

[返回首页](../README.md) · [配置参考](configuration.md) · [首次推送](getting-started.md) · [升级与恢复](operations.md)

本项目使用一个面板和至少一个执行节点。先启动面板，初始化管理员，再在「节点管理」启用内嵌节点或发码[接入独立 Agent](agents.md)。开发分支请使用当前仓库的配置和[本地构建的镜像](agents.md#docker-compose)。同一数据目录只运行一个实例，使用支持文件锁的本地磁盘。对外服务时通过 HTTPS 反向代理访问控制台和 API。

## Docker Compose

镜像 `ghcr.io/luoye663/notifyrelay` 支持 `linux/amd64` 和 `linux/arm64`，以非 root 用户运行，数据持久化在 `/data`。

首次部署会创建新的 `.env`。已有实例请按[升级流程](operations.md)操作。

1. 在空目录中选择与镜像版本配套的 Compose 配置并下载环境变量示例。

单进程部署将 [compose.single.yaml](../compose.single.yaml) 保存为 `compose.yaml`，下载下面的 `.env.example`。双进程部署使用下面两条命令。

```bash
curl -fsSL https://raw.githubusercontent.com/luoye663/NotifyRelay/main/compose.yaml -o compose.yaml
curl -fsSL https://raw.githubusercontent.com/luoye663/NotifyRelay/main/.env.example -o .env.example
```

2. 生成初始化令牌并保存配置。

```bash
umask 077
setup_token="$(openssl rand -base64 32)"
sed "s|^APP_SETUP_TOKEN=.*$|APP_SETUP_TOKEN=${setup_token}|" .env.example > .env
printf '初始化令牌：%s\n' "$setup_token"
```

> 记下输出的初始化令牌，首次打开控制台创建管理员时需要填写。

3. 启动服务并等待就绪。

```bash
docker compose pull
docker compose up -d notifyrelay
curl --fail --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
```

4. 用初始化令牌创建管理员，删除 `.env` 中的 `APP_SETUP_TOKEN`，再执行 `docker compose up -d notifyrelay`。单进程部署在[内嵌节点](agents.md#内嵌节点)中启用所需能力。双进程部署按[同机接入说明](agents.md#docker-compose)完成节点注册。

已有双进程部署切换到单进程时，先备份数据库、主密钥和 Agent 数据卷。停止原来的 Compose 服务，保留卷和项目名，再切换配置，避免两个容器同时占用推送端口。使用原文件名时，每条命令都要指定 `docker compose -f compose.single.yaml`。

Compose 默认将 HTTP 映射到宿主机 `127.0.0.1:8080`，并发布 `26549/tcp`，应用默认关闭[原生推送](#原生推送端口)。镜像标签默认为 `latest`。生产环境建议在 `.env` 中将 `NOTIFYRELAY_VERSION` 固定为具体版本（如 `1.2.3`）。

### 查看日志、更新和停机

```bash
# 查看日志
docker compose logs -f --tail=200

# 更新版本（修改 .env 中的 NOTIFYRELAY_VERSION 后执行）
docker compose pull && docker compose up -d

# 停止服务（保留数据卷）
docker compose down
```

容器以 UID/GID `65532:65532` 运行。使用宿主机目录挂载时，请提前为该用户授予数据目录的读写权限。数据卷包含数据库和自动生成的主密钥，备份时需[分开保存](operations.md)。

## Linux 安装脚本（systemd）

脚本首次安装时监听 `0.0.0.0:8080`。请先限制端口访问，使用同机反向代理时可将配置文件中的 `APP_BIND` 改为 `127.0.0.1:8080` 并重启服务。

安装脚本适用于 Linux `amd64`。首次安装会校验发布包、创建专用用户与目录、生成初始化令牌并启动 systemd 服务。

```bash
curl --fail --proto '=https' --tlsv1.2 \
  https://raw.githubusercontent.com/luoye663/NotifyRelay/main/scripts/install.sh \
  -o install-notifyrelay.sh
sudo sh install-notifyrelay.sh
```

安装后按 [systemd 接入步骤](agents.md#systemd)配置节点。使用 `--version` 指定已发布的版本。原地升级会保留现有配置、数据库与主密钥。

```bash
sudo sh install-notifyrelay.sh --version v1.2.3
```

卸载默认保留数据，交互模式下可选择删除。`--purge` 会永久删除配置、数据和服务用户。

```bash
curl --fail --proto '=https' --tlsv1.2 \
  https://raw.githubusercontent.com/luoye663/NotifyRelay/main/scripts/uninstall.sh \
  -o uninstall-notifyrelay.sh
sudo sh uninstall-notifyrelay.sh
```

## Docker 命令行

在终端中运行以下命令，保存输出的初始化令牌。

```bash
export APP_SETUP_TOKEN="$(openssl rand -base64 32)"
printf '%s\n' "$APP_SETUP_TOKEN"
docker volume create notifyrelay-data
docker run -d \
  --name notifyrelay \
  --restart unless-stopped \
  --read-only \
  --user 65532:65532 \
  --cap-drop ALL \
  --security-opt no-new-privileges:true \
  -p 127.0.0.1:8080:8080 \
  -v notifyrelay-socket:/run/notifyrelay \
  -e APP_AGENT_SOCKET=/run/notifyrelay/agent.sock \
  -e APP_BIND=0.0.0.0:8080 \
  -e APP_DATA_DIR=/data \
  -e APP_SETUP_TOKEN \
  -v notifyrelay-data:/data \
  ghcr.io/luoye663/notifyrelay:latest
```

初始化管理员并发码后，使用权限为 0600 的文件 `agent.env` 配置 `AGENT_JOIN_CODE`。本例只启用外部投递。接入后清除文件中的接入码，保留卷重新创建 Agent 容器。

```bash
docker run -d --name notifyrelay-agent --restart unless-stopped --read-only \
  --user 65532:65532 --cap-drop ALL --security-opt no-new-privileges:true \
  -v notifyrelay-socket:/run/notifyrelay:ro -v notifyrelay-agent-data:/data \
  -e AGENT_MASTER=unix:///run/notifyrelay/agent.sock --env-file agent.env \
  ghcr.io/luoye663/notifyrelay:latest agent --data-dir /data
```

## 手动安装二进制（Linux amd64）

从 [GitHub Releases](https://github.com/luoye663/NotifyRelay/releases) 选择已发布的版本，替换示例版本号。

1. 下载并校验 `notifyd`。

```bash
version=v1.2.3
curl -fLO "https://github.com/luoye663/NotifyRelay/releases/download/${version}/notifyrelay_linux_amd64.tar.gz"
curl -fLO "https://github.com/luoye663/NotifyRelay/releases/download/${version}/SHA256SUMS"
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf notifyrelay_linux_amd64.tar.gz
sudo install -m 0755 notifyd /usr/local/bin/notifyd
notifyd version
```

2. 创建 `notifyrelay` 系统用户与同名组，将 `/var/lib/notifyrelay` 的属主设为 `notifyrelay:notifyrelay`、权限设为 `0700`。把压缩包中的 `notifyrelay.service` 安装到 `/etc/systemd/system/`。

3. 创建 `/etc/notifyrelay/notifyrelay.env`，属主设为 `root:notifyrelay`，权限设为 `0640`。使用 `openssl rand -base64 32` 生成初始化令牌并替换示例值。

```dotenv
APP_BIND=127.0.0.1:8080
APP_DATA_DIR=/var/lib/notifyrelay
APP_LOG_LEVEL=info
APP_LOG_FORMAT=json
APP_TIMEZONE=Asia/Shanghai
APP_SETUP_TOKEN=替换为随机令牌
```

4. 启动服务并检查就绪状态。

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now notifyrelay
sudo systemctl status notifyrelay
curl --fail --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
```

5. 单进程部署可直接在控制台启用内嵌节点。使用独立节点时，创建 `notifyrelay-agent` 系统用户及同名组，安装 `notifyrelay-agent.service`。按 [systemd 接入步骤](agents.md#systemd)设置环境文件并启动 Agent。

## 原生推送端口

在「系统设置 → 原生推送」开启全局开关。在「节点管理」编辑对应 Agent，勾选「原生推送」，填写至少一个手机可访问的公网地址。控制台须通过手机可访问的 HTTPS 域名打开，V4 配对码从请求 Host 生成目录地址。手机通过该地址获取授权节点，并向其中一个节点建立 [NRP/2](push-protocol.md) 会话。

| 模式 | 应用监听端口 | 填入控制台的手机访问地址 |
|---|---|---|
| 仅 TCP | 26549 | `push.example.org:26549` 或 `[2001:db8::1]:26549`。自动生成和续签源站证书，支持 IP 直连 |
| 仅 WSS | 26550 | `wss://push.example.org/v2/push`。二维码不含 TCP 直连地址 |
| 自动选择 | 两个端口 | 两个地址都填。手机首次直连，连续两次网络失败切换，每种网络记住上次同步成功的线路 |

使用 CDN 时，自动模式的直连域名应单独解析到 TCP 服务。若需要隐藏源站地址，请使用仅 WSS 模式并收紧防火墙。切换模式不能收回早先已经分发的直连地址。

内嵌节点使用面板进程的 `APP_PUSH_BIND` 和 `APP_PUSH_WS_BIND`。端口被占用时，保存操作失败并保留旧配置。独立节点的地址、节点组或能力变更会使该 Agent 重新连接。若监听失败，在节点管理中查看提示，排除端口冲突后断开节点触发重连。手机可在「设置 → 推送节点」刷新目录。已使用 V4 的手机可以刷新目录并切换到内嵌节点，无需重新配对。旧版非 V4 客户端需升级并重新配对。解除旧绑定会取消尚未接收的消息，移除本机绑定会清空本机收件箱。

关闭开关并保存后，服务释放两个监听端口，断开现有连接并停止签发二维码。设备绑定仍保留，启用的通道会继续入箱，恢复连接后补发有效期内的消息。需要暂停接收新任务时请另行停用通道。

### 端口映射和配置优先级

- Docker Compose 默认发布 `26549:26549/tcp` 和 `127.0.0.1:26550:26550/tcp`，使用 `compose.yaml` 即可。旧的 `compose.push.yaml` 保留为空的兼容配置。升级时更新 Compose 文件并执行 `docker compose up -d`，使已存在的容器获得端口映射。
- 如宿主机端口已占用，在 `.env` 中设置 `NOTIFYRELAY_PUSH_PORT=36549` 并重建容器。对应的客户端地址可填 `push.example.org:36549`。容器内监听地址保持为 `0.0.0.0:26549`。Docker 即使在应用关闭推送时也会预留映射端口。
- Linux 直接部署通过 `APP_PUSH_BIND` 和 `APP_PUSH_WS_BIND` 指定本机地址。`APP_PUSH_MAX_CONNECTIONS` 控制两个端口共享的连接上限。修改进程参数需重启。
- `APP_PUSH_ENABLED` 提供主节点初始开关。后台保存后以数据库为准。公网地址按节点配置。配置示例见[配置参考](configuration.md#运行时设置)。
- 按需配置防火墙和 NAT。使用四层 TCP 转发时应原样透传 TLS，由 NotifyRelay 终止加密。代理空闲超时建议大于 1290 秒。控制台和 API 的 HTTP 反向代理保持原配置。HTTP 出站代理不参与设备连接。

### WSS 代理与 CDN

应用提供的 26550 是明文 WS 回源口，只允许受控的反向代理访问。默认 Docker 映射仅限宿主机回环地址，`.env` 中用 `NOTIFYRELAY_WS_PORT` 改宿主机端口。代理容器可通过同一私有网络连接 `agent:26550`。避免把不受信任的容器接入该网络。

手机与公网入口之间必须使用 WSS，证书链和主机名由手机系统验证。默认开启 WSS 内层 TLS，手机在隧道内验证节点公钥指纹。见 [V3 升级与通信安全](agents.md#v3-升级与通信安全)。

Nginx 在提供有效 HTTPS 证书的 `server` 块内增加以下精确路径。外部地址使用 `wss://push.example.org/v2/push`。示例按 60 秒心跳设置读写超时，调高心跳上限时需同步检查所有代理。

```nginx
location = /v2/push {
    proxy_pass http://127.0.0.1:26550;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_read_timeout 180s;
    proxy_send_timeout 180s;
    proxy_buffering off;
}
```

Caddy 独立域名示例。

```caddyfile
push.example.org {
    reverse_proxy /v2/push 127.0.0.1:26550 {
        header_up X-Forwarded-For {remote_host}
    }
}
```

使用 Cloudflare 时建议让客户端连接 443，启用 [WebSockets](https://developers.cloudflare.com/network/websockets/)，将 CDN 到 HTTPS 源站的连接设为 [Full (strict)](https://developers.cloudflare.com/ssl/origin-configuration/ssl-modes/full-strict/)，或让本机隧道连接私有 WS 端口。路径需要允许长连接升级、二进制消息以及原样透传子协议，避免缓存、重定向和浏览器交互挑战。CDN 重启或空闲回收后设备会重新连接。心跳上限须短于最短空闲超时，并留出网络延迟。

### 真实来源地址

默认只信任回环地址。服务仅在直接对端属于 `APP_PUSH_WS_TRUSTED_PROXIES` 时读取单个合法的 `X-Forwarded-For` IP。重复字段或逗号分隔的转发链按对端地址计数。没有可信来源时，代理后的设备会共用每秒 64 次接入的 IP 限额。

使用宿主机代理和 Docker 端口映射时，容器中看到的对端可能是网桥网关。核实该地址后单独配置，例如 `APP_PUSH_WS_TRUSTED_PROXIES=172.18.0.1/32`。不要信任整个公网。最后一跳代理必须覆盖转发头。前方还有 CDN 时，先在代理上仅针对可信 CDN 来源恢复真实地址，再把该地址写入转发头。

### 证书与备份

内嵌节点使用主库中的加密推送身份，备份数据库时须保存匹配的 `master.key`。独立 Agent 使用数据目录中的 `push.key` 为 TCP 和 WSS 内层 TLS 签发有效期 365 天的证书，保持公钥不变并每日续签。出现身份异常时核对设备时间及「节点管理」中的公钥指纹。每个 Agent 的数据目录单独保存，主节点备份不包含这些私钥。

### 检查监听状态

「节点管理」显示各节点的接入状态和推送监听错误。`GET /api/admin/v1/devices` 的 `tcp_listening`、`ws_listening` 表示是否有在线节点已启动相应端口。

Docker 发布端口与应用监听相互独立。关闭推送时，容器内没有推送监听，客户端无法建立 NRP/2 会话。使用 `docker-proxy` 的主机可能先完成 TCP 握手再关闭连接，单看端口探测结果无法判断服务是否可用。可在 Linux 宿主机检查容器网络命名空间中的实际监听情况。

```bash
pid=$(docker inspect -f '{{.State.Pid}}' "$(docker compose ps -q agent)")
sudo nsenter --target "$pid" --net ss -ltn 'sport = :26549 or sport = :26550'
```

接下来按[通道配置](providers.md#notifyrelay-客户端)配对。通过 `/metrics` 查看[在线与回执指标](operations.md#原生推送监控)。

## 反向代理（Nginx）

使用 Nginx 终止 TLS。将以下示例中的域名、证书和私钥路径替换为实际值。静态资源使用独立缓存策略，管理端 SSE 事件流关闭缓冲。

```nginx
server {
    listen 443 ssl http2;
    server_name notify.example.com;

    ssl_certificate /etc/nginx/tls/fullchain.pem;
    ssl_certificate_key /etc/nginx/tls/privkey.pem;

    # 1. 带哈希的静态资源沿用 notifyd 返回的缓存策略
    location ^~ /assets/ {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $remote_addr;

        proxy_cache off;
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

    # Agent V3 使用独立的 WebSocket 长连接，后端端口只允许可信代理访问
    location = /api/agent/v3/connect {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 120s;
        proxy_buffering off;
    }

    # 4. 页面、设备目录与 API
    location / {
        client_max_body_size 10m;
        proxy_cache off;
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $remote_addr;
    }
}
```

- 推荐开启 HTTP/2（`listen 443 ssl http2`），管理端 SSE 与常规 API 请求可复用同一连接。
- 直接访问 `/channels` 等页面时，notifyd 会返回前端入口 HTML。请将页面路径原样转发，并让浏览器重新验证入口 HTML。带哈希的静态资源由 notifyd 设置长期缓存，避免在 Nginx 中覆盖缺失资源的缓存策略。
- `Host`、`X-Forwarded-Proto` 和 `X-Forwarded-For` 需按示例覆盖为单值。使用 `$remote_addr` 传递客户端 IP，并限制 `8080` 端口仅允许受信任的反向代理访问。
