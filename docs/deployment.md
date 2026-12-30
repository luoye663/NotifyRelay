# 部署指南

[返回首页](../README.md) · [节点管理](agents.md) · [配置参考](configuration.md) · [首次推送](getting-started.md) · [升级与恢复](operations.md#升级与停机)

大多数用户只需按 **[快速部署（Docker Compose）](#快速部署docker-compose)** 即可在几分钟内启动服务。需要通过域名对外访问时，再配置 **[反向代理（Nginx）](#反向代理nginx)**。

| 你的需求 | 推荐入口 |
|---|---|
| 单机快速启动（推荐） | [快速部署（Docker Compose）](#快速部署docker-compose) · [Linux 安装脚本](#linux-安装脚本systemd) |
| 使用已有 PostgreSQL 实例 | [PostgreSQL 16+ 部署、角色权限与恢复](postgresql.md) |
| 配置域名与 HTTPS 访问 | [反向代理（Nginx）](#反向代理nginx) |
| 进程隔离或非 Compose 安装 | [同机双进程](#同机双进程docker-compose) · [Docker 命令行](#docker-命令行) · [手动二进制](#手动安装二进制linux-amd64-和-arm64) |
| 按需扩展（可选） | [独立部署 Agent（多机/异地）](#独立部署-agent) · [原生推送端口（手机和浏览器）](#原生推送端口) · [进阶选项](#进阶选项) |

> **从旧版升级？** 请先阅读 [V4 升级与通信安全](agents.md#v4-升级与通信安全)，并保留原配置、数据卷与密钥。**内嵌节点默认关闭**，从无 Agent 的旧版升级后需在控制台启用内嵌节点或接入独立 Agent。

## 快速部署（Docker Compose）

默认使用 SQLite。选择 PostgreSQL 时请在首次启动前加入 [Compose 叠加配置](postgresql.md#docker-compose)，后续拉取、升级和重建也要保留该配置。单容器同时运行控制台、API 与内嵌执行节点，默认使用 `ghcr.io/luoye663/notifyrelay:latest`（支持 `linux/amd64` 和 `linux/arm64`）。

### 1. 下载配置并生成初始化令牌

在目标目录执行以下命令，下载[单进程配置](../compose.single.yaml)并生成首次创建管理员所需的 `APP_SETUP_TOKEN`：

```bash
mkdir -p notifyrelay && cd notifyrelay
base=https://raw.githubusercontent.com/luoye663/NotifyRelay/main
curl -fsSL "${base}/compose.single.yaml" -o compose.yaml
curl -fsSL "${base}/.env.example" -o .env.example

umask 077
setup_token="$(openssl rand -base64 32)"
sed "s|^APP_SETUP_TOKEN=.*$|APP_SETUP_TOKEN=${setup_token}|" .env.example > .env
printf '初始化令牌：%s\n' "$setup_token"
```

### 2. 启动服务

```bash
docker compose pull
docker compose up -d
curl --fail --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
```

### 3. 创建管理员并启用内嵌节点

1. 在部署主机打开 `http://127.0.0.1:8080`（或通过已配置的 [HTTPS 域名](#反向代理nginx) 访问）。
2. 输入终端输出的初始化令牌[创建管理员](getting-started.md#1-初始化管理员)（忘记可查看 `.env`，启动日志不会打印）。**创建后无需删除 `APP_SETUP_TOKEN` 或重建容器**；如需减少明文留存，可在方便时[清理初始化令牌](configuration.md#清理初始化令牌可选)。
3. 进入 **节点管理 → 内嵌节点**，勾选 **启用内嵌节点** 和 **外部投递**，保留默认组并保存。

完成！接下来按 [快速上手](getting-started.md#2-创建并测试通道) 测试 Fake 通道、配置路由并发送第一条通知。

### 常用管理命令

```bash
# 查看日志
docker compose logs -f --tail=200

# 更新到最新镜像
docker compose pull && docker compose up -d

# 停止服务（保留数据卷）
docker compose down
```

## 反向代理（Nginx）

对外提供控制台和 API 时，使用 Nginx 终止 TLS（推荐开启 HTTP/2，让管理端 SSE 与常规 API 复用同一连接）。将示例中的域名、证书和私钥路径替换为实际值。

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
        expires off;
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

    # 4. 客户端原生推送 WSS 通道（浏览器扩展需要）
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

    # 5. Agent V4 WebSocket 长连接（仅部署远端独立 Agent 时需要）
    location = /api/agent/v4/connect {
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

    # 6. 页面、设备目录与 API
    location / {
        client_max_body_size 10m;
        proxy_cache off;
        expires off;
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $remote_addr;
    }
}
```

- `Host`、`X-Forwarded-Proto` 和 `X-Forwarded-For` 需按示例覆盖为单值，使用 `$remote_addr` 传递客户端 IP，并限制 `8080` 端口仅允许受信任的反向代理访问。
- 不要在 Nginx 上层或 CDN 使用 `add_header Cache-Control` 等规则覆盖服务返回的缓存策略。

<details>
<summary>缓存策略与前端资源加载排查</summary>

- 将页面路径和查询参数原样转发给 `notifyd`。首页、`/index.html`、`/channels` 等页面以及 `/startup.js` 返回 `Cache-Control: no-store`。带哈希的 `/assets/` 资源可缓存一年，已移除的资源返回 `404` 和 `no-store`。
- 若代理曾缓存旧入口或错误响应，升级时请清除对应缓存。可用 `curl -I` 对比直连端口和公网域名下相同路径的响应头。
- 入口脚本加载失败时，控制台会自动重新获取脚本和页面一次；若仍失败，点击「重新加载」。已打开的控制台若在切换页面时提示资源加载失败，保存当前工作后刷新页面即可。

</details>

## 其他部署方式

以下方式按需选择；如果你已使用上面的单进程 Docker Compose，可直接跳过本节。

### Linux 安装脚本（systemd）

适用于 Linux `amd64` 和 `arm64`。脚本会自动校验发布包、创建专用用户与目录、生成初始化令牌（显示在终端并写入 `/etc/notifyrelay/notifyrelay.env`）并启动 systemd 服务。

> **安全提示**：首次安装默认监听 `0.0.0.0:8080`，请先限制端口访问。若使用同机反向代理，可将配置文件中的 `APP_BIND` 改为 `127.0.0.1:8080` 并重启服务。

```bash
curl --fail --proto '=https' --tlsv1.2 \
  https://raw.githubusercontent.com/luoye663/NotifyRelay/main/scripts/install.sh \
  -o install-notifyrelay.sh
sudo sh install-notifyrelay.sh
```

创建管理员后，可在控制台[启用内嵌节点](agents.md#内嵌节点)，或按 [systemd 接入步骤](agents.md#systemd)启动同机 Agent。

<details>
<summary>指定版本、原地升级与卸载</summary>

使用 `--version` 指定已发布的版本；原地升级会保留现有配置、数据库与主密钥：

```bash
sudo sh install-notifyrelay.sh --version v1.2.3
```

卸载默认保留数据（交互模式下可选择删除）；追加 `--purge` 会永久删除配置、数据和服务用户：

```bash
curl --fail --proto '=https' --tlsv1.2 \
  https://raw.githubusercontent.com/luoye663/NotifyRelay/main/scripts/uninstall.sh \
  -o uninstall-notifyrelay.sh
sudo sh uninstall-notifyrelay.sh
```

</details>

### 同机双进程（Docker Compose）

适合希望将主节点与执行节点拆分为两个独立容器运行的场景，两者通过共享的 `agent-socket` 卷使用 Unix 套接字通信。

1. 下载[同机双进程配置](../compose.yaml)并生成初始化令牌：

```bash
mkdir -p notifyrelay && cd notifyrelay
base=https://raw.githubusercontent.com/luoye663/NotifyRelay/main
curl -fsSL "${base}/compose.yaml" -o compose.yaml
curl -fsSL "${base}/.env.example" -o .env.example

umask 077
setup_token="$(openssl rand -base64 32)"
sed "s|^APP_SETUP_TOKEN=.*$|APP_SETUP_TOKEN=${setup_token}|" .env.example > .env
printf '初始化令牌：%s\n' "$setup_token"
```

2. 先启动主节点并创建管理员：

```bash
docker compose pull
docker compose up -d notifyrelay
curl --fail --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
```

3. 接入同机 Agent：
   - 在控制台进入 **节点管理 → 默认组 → 添加节点**，填写名称、勾选 **外部投递** 并保存（接入码仅显示一次，10 分钟内有效）。
   - 将弹窗中的整行 `AGENT_JOIN_CODE=...` 复制到 `.env` 覆盖原有的空值，启动 Agent：`docker compose up -d agent`。
   - 确认节点在线后，从 `.env` 删除接入码一行，再次执行 `docker compose up -d agent`（保留 `agent-data` 卷以复用身份）。

<details>
<summary>数据卷说明与双进程切换单进程</summary>

- 主节点和 Agent 分别使用 `notifyrelay-data` 和 `agent-data` 保存状态，Agent 只读挂载 `agent-socket` 卷。
- 已有双进程部署切换到单进程时，先备份数据库、主密钥和 Agent 数据卷。停止原来的 Compose 服务，保留卷和项目名，再切换配置，避免两个容器同时占用推送端口。若保留原文件名 `compose.single.yaml`，每条命令都需指定 `-f compose.single.yaml`。

</details>

### Docker 命令行

不使用 Docker Compose 时，可直接通过 `docker run` 启动主节点与同机 Agent。

<details>
<summary>展开 docker run 启动命令</summary>

1. 启动主节点并记下输出的初始化令牌：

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

2. 初始化管理员并发码后，使用权限为 `0600` 的 `agent.env` 配置 `AGENT_JOIN_CODE` 启动同机 Agent（本例仅启用外部投递）。接入后清除文件中的接入码，保留卷重新创建 Agent 容器：

```bash
docker run -d --name notifyrelay-agent --restart unless-stopped --read-only \
  --user 65532:65532 --cap-drop ALL --security-opt no-new-privileges:true \
  -v notifyrelay-socket:/run/notifyrelay:ro -v notifyrelay-agent-data:/data \
  -e AGENT_MASTER=unix:///run/notifyrelay/agent.sock --env-file agent.env \
  ghcr.io/luoye663/notifyrelay:latest agent --data-dir /data
```

</details>

### 手动安装二进制（Linux amd64 和 arm64）

不使用 Docker 或安装脚本时，可从 [GitHub Releases](https://github.com/luoye663/NotifyRelay/releases) 手动下载发布包并配置 systemd。

<details>
<summary>展开手动安装步骤</summary>

1. 下载并校验 `notifyd`（替换示例版本号和架构）：

```bash
version=v1.2.3
arch=amd64  # ARM64 主机使用 arm64
curl -fLO "https://github.com/luoye663/NotifyRelay/releases/download/${version}/notifyrelay_linux_${arch}.tar.gz"
curl -fLO "https://github.com/luoye663/NotifyRelay/releases/download/${version}/SHA256SUMS"
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf notifyrelay_linux_${arch}.tar.gz
sudo install -m 0755 notifyd /usr/local/bin/notifyd
notifyd version
```

2. 创建 `notifyrelay` 系统用户与同名组，将 `/var/lib/notifyrelay` 的属主设为 `notifyrelay:notifyrelay`、权限设为 `0700`。把压缩包中的 `notifyrelay.service` 安装到 `/etc/systemd/system/`。

3. 创建 `/etc/notifyrelay/notifyrelay.env`，属主设为 `root:notifyrelay`，权限设为 `0640`。示例仅监听回环地址，请在本机完成初始化；若改为监听非回环地址，首次启动前用 `openssl rand -base64 32` 生成令牌并增加 `APP_SETUP_TOKEN=生成的令牌`：

```dotenv
APP_BIND=127.0.0.1:8080
APP_DATA_DIR=/var/lib/notifyrelay
APP_LOG_LEVEL=info
APP_LOG_FORMAT=json
APP_TIMEZONE=Asia/Shanghai
```

4. 启动服务并检查就绪状态：

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now notifyrelay
sudo systemctl status notifyrelay
curl --fail --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
```

5. 单进程部署可直接在控制台启用内嵌节点。使用独立节点时，创建 `notifyrelay-agent` 系统用户及同名组，安装 `notifyrelay-agent.service`，按 [systemd 接入步骤](agents.md#systemd)配置并启动 Agent。

</details>

## 独立部署 Agent

> **按需查看**：仅在已有主节点、需要在其他机器增加投递出口或手机接入点时使用。单机部署可跳过本节。

远端机器只运行 `notifyd agent` 并使用独立数据目录，主节点的数据库、`master.key` 和初始化令牌留在主节点上。仅做外部投递时，Agent 主动连出，无需开放入站端口。

### 1. 在主节点准备接入

1. 为面板配置 [HTTPS 反向代理](#反向代理nginx)，确保 `/api/agent/v4/connect` 支持 WebSocket 升级并透传子协议。两台机器保持时钟同步，远端须能访问面板 WSS 地址和目标通知平台。
2. 在 **节点管理** 选择[节点组](agents.md#节点组怎么用)，点击 **添加节点**，填写名称、优先级和并发容量，按需勾选 **外部投递** 或 **原生推送**（手机推送需填写手机可达地址，详见[原生推送端口](#原生推送端口)）。
3. 保存后复制弹窗中的「异地连接」和接入码两行。接入码仅显示一次、10 分钟内有效，每台 Agent 单独发码；过期可在该节点的「管理」中重新发码。

### 2. 在远端启动 Agent（Docker Compose）

在远端空目录下载 [compose.agent.yaml](../compose.agent.yaml) 并创建权限为 `0600` 的 `.env`：

```bash
curl -fsSL https://raw.githubusercontent.com/luoye663/NotifyRelay/main/compose.agent.yaml -o compose.agent.yaml
umask 077 && touch .env && chmod 600 .env
```

将控制台提供的两行写入 `.env`（省略 `NOTIFYRELAY_VERSION` 时默认使用 `latest`；若主节点已[固定镜像版本](#固定镜像版本可选)，请保持版本一致）：

```dotenv
AGENT_MASTER=wss://panel.example.com/api/agent/v4/connect
AGENT_JOIN_CODE=替换为该节点的一次性接入码
```

> 仅做外部投递时，可删除 `compose.agent.yaml` 中的 `ports` 段，避免 Docker 预留推送端口。

启动并查看日志：

```bash
docker compose -f compose.agent.yaml pull
docker compose -f compose.agent.yaml up -d agent
docker compose -f compose.agent.yaml logs --tail 30 agent
```

确认控制台显示节点在线后，从 `.env` 中**只删除 `AGENT_JOIN_CODE` 一行**，重建容器以复用已保存的身份（日常升级保持项目名和 `agent-data` 卷不变，避免执行 `down -v` 删除 `agent.identity` 与 `push.key`）：

```bash
docker compose -f compose.agent.yaml up -d agent
docker compose -f compose.agent.yaml ps
```

<details>
<summary>使用远端二进制（前台运行 / systemd 托管）</summary>

先按[手动安装二进制](#手动安装二进制linux-amd64-和-arm64)的第 1 步下载并校验同版本的 `notifyd`（跳过面板服务安装），再按需选择以下方式：

**前台运行**（输入接入码时只粘贴等号右侧的值）：

```bash
export AGENT_MASTER=wss://panel.example.com/api/agent/v4/connect
read -rsp '输入一次性接入码 ' AGENT_JOIN_CODE
AGENT_JOIN_CODE="$AGENT_JOIN_CODE" notifyd agent --data-dir ./agent-data
unset AGENT_JOIN_CODE
```

确认在线后按 `Ctrl+C` 停止，之后使用 `notifyd agent --data-dir ./agent-data` 启动即可。

**systemd 托管**（使用发布包中的 [notifyrelay-agent.service](../packaging/notifyrelay-agent.service)；服务文件引用了 `notifyrelay` 附加组，即使远端没有面板也要创建该组）：

```bash
getent group notifyrelay >/dev/null || sudo groupadd --system notifyrelay
getent passwd notifyrelay-agent >/dev/null || sudo useradd --system --user-group \
  --home-dir /var/lib/notifyrelay-agent --shell /usr/sbin/nologin notifyrelay-agent
sudo install -m 0644 notifyrelay-agent.service /etc/systemd/system/
sudo install -d -m 0750 /etc/notifyrelay
sudo install -d -m 0700 -o notifyrelay-agent -g notifyrelay-agent /var/lib/notifyrelay-agent
sudo touch /etc/notifyrelay/agent.env
sudo chmod 0600 /etc/notifyrelay/agent.env
sudoedit /etc/notifyrelay/agent.env
```

在 `/etc/notifyrelay/agent.env` 中填入 `AGENT_MASTER` 和 `AGENT_JOIN_CODE` 两行（若已在前台注册，先停前台进程，将 `agent.identity` 和 `push.key` 迁入 `/var/lib/notifyrelay-agent` 且设为 `notifyrelay-agent:notifyrelay-agent`、`0600`，环境文件仅需 `AGENT_MASTER`）。

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now notifyrelay-agent
sudo journalctl -u notifyrelay-agent -n 30
```

上线后删除环境文件中的 `AGENT_JOIN_CODE` 一行，再执行 `sudo systemctl restart notifyrelay-agent`。

</details>

### 3. 验证与排错

1. 在 **节点管理** 确认节点在线且连接方式为 WSS，核对 Agent 启动日志中的 `master_fingerprint` 与控制台「管理」中的主节点签名公钥指纹一致。
2. **验证外部投递**：创建 [Fake 测试通道](getting-started.md#2-创建并测试通道)，将「执行节点组」设为新节点所在组并点击测试（需单独验证时可让该节点独占测试组）。
3. **验证原生推送**：开启原生推送并在 NotifyRelay 通道的「授权推送节点组」中选中该组，手机刷新目录并连接后发送测试消息。

> 若未上线，检查日志错误、面板域名证书、`/api/agent/v4/connect` 代理配置、接入码有效期及数据目录权限。若在线但任务一直等待，检查通道选组、「外部投递」开关、维护状态及并发名额。

## 原生推送端口

> **按需查看**：仅在使用 NotifyRelay 手机或浏览器客户端时配置。只投递到 Telegram、企业微信、钉钉、飞书、邮件或 Webhook 时可跳过本节。

### 快速开启

1. 通过客户端可访问的 **HTTPS 域名**打开控制台（V4 配对码会从请求 Host 生成目录地址）。
2. 在 **系统设置 → 原生推送** 开启全局开关。
3. 在 **节点管理** 编辑对应节点（内嵌节点或独立 Agent），勾选 **原生推送**，按需填写至少一个客户端可访问的公网地址：

| 模式 | 应用监听端口 | 填入控制台的客户端访问地址 |
|---|---|---|
| 仅 TCP | `26549` | `push.example.org:26549` 或 `[2001:db8::1]:26549`（自动签发和续签证书，支持 IP 直连） |
| 仅 WSS | `26550` | `wss://push.example.org/v2/push`（二维码不含 TCP 直连地址） |
| 自动选择 | 两个端口 | 两个地址都填（手机优先直连，连续两次网络失败切换，并按网络记住上次成功线路） |

**浏览器扩展**需要「仅 WSS」或「自动选择」，双线路节点使用 WSS。请先更新主节点与接收扩展连接的独立 Agent。反向代理需透传原始 `Origin` 和子协议，允许 `chrome-extension://` 和 `moz-extension://` 扩展来源。由推送监听器校验来源格式，主节点验证设备凭据和组授权。面板 HTTPS 和节点 WSS 的证书都应受浏览器信任。

配置完成后按 [通道配置](providers.md#notifyrelay-客户端) 配对，可通过 `/metrics` 查看 [在线与回执指标](operations.md#原生推送监控)。

### WSS 反向代理

`26550` 是明文 WS 回源端口，仅允许受信任的反向代理访问（Compose 默认仅映射到宿主机回环地址 `127.0.0.1:26550`；容器间可通过私有网络连接 `notifyrelay:26550` 或 `agent:26550`）。客户端的公网 WebSocket 入口必须使用 WSS，默认同时开启 WSS 内层 TLS（见 [V4 升级与通信安全](agents.md#v4-升级与通信安全)）。

- **Nginx**：与面板同域名时直接使用[反向代理（Nginx）](#反向代理nginx)中的 `location = /v2/push` 段；使用独立域名时，在配置好 HTTPS 证书的 `server` 块内加入该段（超时示例按 60 秒心跳设置，调高心跳上限时需同步调大代理超时）。
- **Caddy**（独立域名示例）：

```caddyfile
push.example.org {
    reverse_proxy /v2/push 127.0.0.1:26550 {
        header_up X-Forwarded-For {remote_host}
    }
}
```

### 真实来源地址

默认只信任回环地址。服务仅在直接对端属于 `APP_PUSH_WS_TRUSTED_PROXIES` 时读取单个合法的 `X-Forwarded-For` IP；重复字段或逗号分隔链按对端地址计数。未配置可信代理时，代理后的所有设备会共用每秒 64 次接入的 IP 限额。

使用宿主机代理加 Docker 端口映射时，容器看到的对端通常是网桥网关。核实该地址后单独放行（例如 `APP_PUSH_WS_TRUSTED_PROXIES=172.18.0.1/32`），切勿信任整个公网。最后一跳代理必须覆盖转发头；前方有 CDN 时，先在代理上仅针对可信 CDN 来源恢复真实 IP 再写入转发头。

<details>
<summary>端口映射冲突、配置优先级与 Cloudflare / CDN 注意事项</summary>

- **Docker 端口映射**：Compose 默认发布 `26549:26549/tcp` 和 `127.0.0.1:26550:26550/tcp`（单进程由 `notifyrelay` 发布，双进程及远端由 `agent` 发布）。宿主机端口冲突时，在 `.env` 修改 `NOTIFYRELAY_PUSH_PORT` 或 `NOTIFYRELAY_WS_PORT` 并重建容器（容器内端口固定；Docker 在应用关闭推送时仍会预留映射端口）。旧的 `compose.push.yaml` 仅保留为空的兼容配置。
- **二进制配置与优先级**：Linux 直接部署通过 `APP_PUSH_BIND`、`APP_PUSH_WS_BIND` 和 `APP_PUSH_MAX_CONNECTIONS` 控制监听与连接上限（修改后需重启）。`APP_PUSH_ENABLED` 仅作初始值，后台保存后以数据库为准；详见[配置参考](configuration.md#运行时设置)。
- **四层 TCP 转发**：使用四层代理时须原样透传 TLS，由 NotifyRelay 终止加密，代理空闲超时建议大于 1290 秒。HTTP 出站代理不参与手机设备连接。
- **CDN 与 Cloudflare**：使用 CDN 时，自动模式的直连域名应单独解析到 TCP 源站；若需隐藏源站请使用仅 WSS 模式并收紧防火墙（切换模式无法收回早先已分发的直连地址）。Cloudflare 建议走 443 端口、启用 [WebSockets](https://developers.cloudflare.com/network/websockets/)、SSL 模式设为 [Full (strict)](https://developers.cloudflare.com/ssl/origin-configuration/ssl-modes/full-strict/)（或通过本机隧道连接私有 WS 端口），允许长连接升级、二进制消息和子协议透传，并避免缓存、重定向和交互质询。心跳上限须短于链路最短空闲超时。
- **变更与关闭行为**：内嵌节点端口冲突时保存失败并保留旧配置；独立节点配置变更会触发重连。已有 V4 手机可在「设置 → 推送节点」刷新目录，旧版非 V4 客户端需升级并重新配对。关闭全局开关会释放端口并断开连接，但保留设备绑定与离线入箱，恢复连接后补发有效期内的消息。

</details>

<details>
<summary>证书备份与容器内监听状态排查</summary>

- **证书与密钥**：内嵌节点使用主库中的加密推送身份，备份数据库时须配套保存 `master.key`。独立 Agent 使用各自数据目录中的 `push.key` 签发 365 天证书（公钥不变、每日续签），主节点备份不包含各 Agent 私钥。身份异常时核对设备时间与「节点管理」中的公钥指纹。
- **检查监听状态**：在「节点管理」或 `GET /api/admin/v1/devices` 的 `tcp_listening` / `ws_listening` 字段查看状态。由于 `docker-proxy` 在容器未监听时也可能先完成 TCP 握手再断开，可在 Linux 宿主机直接检查容器网络命名空间：

```bash
# 单进程将 agent 改为 notifyrelay；独立部署加 -f compose.agent.yaml
pid=$(docker inspect -f '{{.State.Pid}}' "$(docker compose ps -q agent)")
sudo nsenter --target "$pid" --net ss -ltn 'sport = :26549 or sport = :26550'
```

</details>

## 进阶选项

### 固定镜像版本（可选）

默认保留 `NOTIFYRELAY_VERSION=latest` 即可。多台机器在不同时间拉取 `latest` 可能获得不同版本；需要统一版本时在启动前执行以下设置：

1. 从 [GitHub Releases](https://github.com/luoye663/NotifyRelay/releases) 选择支持 Agent V4 的版本标签（如 `v1.2.3`），下载配置时将 URL 中的 `main` 替换为该标签（远端 `compose.agent.yaml` 亦同）。
2. 在主节点及每台[独立 Agent](#独立部署-agent) 的 `.env` 中写入同一版本：

```dotenv
NOTIFYRELAY_VERSION=v1.2.3
```

升级时先统一修改各处版本号，再按[升级流程](operations.md#升级与停机)同步更新。

### 本地构建镜像

仅在部署尚未发布的开发分支时使用。主节点和独立 Agent 须使用同一镜像版本，在各目标机构建或导入对应架构的镜像：

```bash
docker build -t ghcr.io/luoye663/notifyrelay:distributed-dev .
```

主节点将当前分支的 `compose.single.yaml` 或 `compose.yaml` 另存为 `compose.yaml`，复制同一分支的 [.env.example](../.env.example) 并生成初始化令牌；远端复制同一分支的 [compose.agent.yaml](../compose.agent.yaml)。在各自的 `.env` 中设置 `NOTIFYRELAY_VERSION=distributed-dev`，启动时跳过 `docker compose pull` 并加上 `--pull never`（如 `docker compose up -d --pull never`）。

### 数据目录与运行约束

- 同一数据目录同时只允许运行一个实例，且需位于支持文件锁的本地磁盘。
- 容器以 UID/GID `65532:65532` 运行。使用宿主机目录替代命名卷挂载时，请提前为该用户授予数据目录读写权限。
- 数据卷保存自动生成的 `master.key`、备份及升级文件，SQLite 部署还包含数据库文件。备份时需[分开保存主密钥与数据库](operations.md)。
