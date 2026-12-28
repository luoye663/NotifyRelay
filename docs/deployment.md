# 部署指南

[返回首页](../README.md) · [节点管理](agents.md) · [配置参考](configuration.md) · [首次推送](getting-started.md) · [升级与恢复](operations.md#升级与停机)

主节点提供管理控制台、API、数据库和队列。投递通知或接入手机还需要至少一个具备相应能力的执行节点。可以先用内嵌节点，之后随时增加独立 Agent。

| 场景 | 在哪台机器运行 | 部署入口 |
|---|---|---|
| 单机，只运行一个进程 | 主机运行面板，在控制台启用内嵌节点 | [单进程 Compose](#docker-compose) · [内嵌节点设置](agents.md#内嵌节点) |
| 同机，面板和 Agent 分开运行 | 主机运行两个服务，通过 Unix Socket 通信 | [双进程 Compose](#docker-compose) · [同机二进制](agents.md#二进制) · [systemd](agents.md#systemd) |
| 已有面板，增加异地出口或手机接入点 | 远端机器只运行 Agent，通过 WSS 主动连接面板 | [独立部署 Agent](#独立部署-agent) |

主节点也可选择 [Linux 安装脚本](#linux-安装脚本systemd)、[Docker 命令行](#docker-命令行)或[手动安装二进制](#手动安装二进制linux-amd64)。同一数据目录只运行一个实例，使用支持文件锁的本地磁盘。对外提供控制台和 API 时配置 [HTTPS 反向代理](#反向代理nginx)。

已有实例先查看 [V3 升级与通信安全](agents.md#v3-升级与通信安全)，保留原配置、数据卷和密钥。**内嵌节点默认关闭**，从没有 Agent 的旧版升级后，需要启用内嵌节点或接入独立 Agent 才能执行外部投递。

## Docker Compose

首次部署默认使用 `ghcr.io/luoye663/notifyrelay:latest`，支持 `linux/amd64` 和 `linux/arm64`，无需填写版本号。需要控制升级时间时可以[固定镜像版本](#固定镜像版本可选)。

以下命令从 `main` 下载配置，适用于已发布的功能。部署尚未发布的分支时，请使用[当前分支的配置和本地镜像](#本地构建镜像)。

### 选择配置文件

在空目录中执行以下命令，默认下载[单进程配置](../compose.single.yaml)。如需[同机双进程](../compose.yaml)，将第一行改为 `file=compose.yaml`。两种配置都保存为 `compose.yaml`。

```bash
file=compose.single.yaml
base=https://raw.githubusercontent.com/luoye663/NotifyRelay/main
curl -fsSL "${base}/${file}" -o compose.yaml
curl -fsSL "${base}/.env.example" -o .env.example
```

### 生成初始化令牌

在同一终端执行以下命令。命令会用 OpenSSL 生成 `APP_SETUP_TOKEN`，写入 `.env` 并在当前终端显示。首次创建管理员时填写这个值。忘记令牌时可查看 `.env`，服务启动日志不会显示它。

```bash
umask 077
setup_token="$(openssl rand -base64 32)"
sed "s|^APP_SETUP_TOKEN=.*$|APP_SETUP_TOKEN=${setup_token}|" .env.example > .env
printf '初始化令牌：%s\n' "$setup_token"
```

### 启动主节点

```bash
docker compose pull
docker compose up -d notifyrelay
curl --fail --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
```

在部署主机打开[管理控制台](http://127.0.0.1:8080)，或通过已配置的 HTTPS 域名访问。用初始化令牌[创建管理员](getting-started.md#1-初始化管理员)后，直接继续配置执行节点。**无需删除 `APP_SETUP_TOKEN` 或重建容器。** 如需减少明文凭据留存，可在方便时[清理初始化令牌](configuration.md#清理初始化令牌可选)。

### 启用执行节点

- 使用**单进程**配置时，在「节点管理 → 内嵌节点」勾选「启用内嵌节点」和「外部投递」，保留默认组并保存。无需接入码。
- 使用**同机双进程**配置时，在「节点管理 → 默认组 → 添加节点」填写名称，勾选「外部投递」并保存。接入码只显示一次，10 分钟内有效。将弹窗里的整行 `AGENT_JOIN_CODE=...` 复制到 `.env` 覆盖原有的空值，执行 `docker compose up -d agent`。确认节点在线后删除接入码一行，再执行 `docker compose up -d agent`，保留 `agent-data` 卷以复用身份。

双进程的两个容器通过 `agent-socket` 卷共享 Unix 套接字，Agent 只读挂载该卷。主节点和 Agent 分别使用 `notifyrelay-data` 和 `agent-data` 保存状态。

确认节点在线后，按[快速上手](getting-started.md#2-创建并测试通道)测试 Fake 通道、配置路由并发送第一条通知。接入手机还需配置[原生推送端口](#原生推送端口)。

已有双进程部署切换到单进程时，先备份数据库、主密钥和 Agent 数据卷。停止原来的 Compose 服务，保留卷和项目名，再切换配置，避免两个容器同时占用推送端口。使用原文件名时，每条命令都要指定 `docker compose -f compose.single.yaml`。

### 固定镜像版本（可选）

默认配置保留 `NOTIFYRELAY_VERSION=latest` 即可。多台机器在不同时间拉取 `latest` 可能获得不同版本。若需要统一版本，请在启动前完成以下设置。

1. 从 [GitHub Releases](https://github.com/luoye663/NotifyRelay/releases) 选择支持 Agent V3 的发布版本。下载配置时，将上述地址中的 `main` 换成相应的 Git 标签，例如 `v1.2.3`。远端的 `compose.agent.yaml` 也使用同一标签。
2. 在主节点的 `.env` 中修改 `NOTIFYRELAY_VERSION`，并在每台[独立 Agent](#独立部署-agent) 的 `.env` 中添加同一设置。将示例值替换为选定版本。

```dotenv
NOTIFYRELAY_VERSION=v1.2.3
```

升级时先将各处的版本号改为目标版本，再按[升级流程](operations.md#升级与停机)同步更新主节点和 Agent。

### 本地构建镜像

部署尚未发布的分支时，在仓库根目录构建镜像。主节点和独立 Agent 使用同一版本，在每台目标机上构建或导入对应架构的镜像。

```bash
docker build -t ghcr.io/luoye663/notifyrelay:distributed-dev .
```

主节点将当前分支的单进程或双进程配置另存为 `compose.yaml`，复制同一分支的 [.env.example](../.env.example)，再[生成初始化令牌](#生成初始化令牌)。远端复制同一分支的 [compose.agent.yaml](../compose.agent.yaml)，按[独立部署 Agent](#独立部署-agent)准备 `.env`。启动前在各自的 `.env` 中设置 `NOTIFYRELAY_VERSION=distributed-dev`。

使用本地镜像时跳过 `docker compose pull`，每次启动或重建都加上 `--pull never`，例如 `docker compose up -d --pull never notifyrelay`。

### 查看日志、更新和停机

```bash
# 查看日志
docker compose logs -f --tail=200

# 拉取并应用最新镜像，使用 latest 时无需修改 .env
docker compose pull && docker compose up -d

# 停止服务（保留数据卷）
docker compose down
```

容器以 UID/GID `65532:65532` 运行。使用宿主机目录挂载时，请提前为该用户授予数据目录的读写权限。数据卷包含数据库和自动生成的主密钥，备份时需[分开保存](operations.md)。

## Linux 安装脚本（systemd）

脚本首次安装时监听 `0.0.0.0:8080`。请先限制端口访问，使用同机反向代理时可将配置文件中的 `APP_BIND` 改为 `127.0.0.1:8080` 并重启服务。

安装脚本适用于 Linux `amd64`。首次安装会校验发布包、创建专用用户与目录并启动 systemd 服务。安装脚本生成的初始化令牌会显示在安装终端，并写入 `/etc/notifyrelay/notifyrelay.env`。

```bash
curl --fail --proto '=https' --tlsv1.2 \
  https://raw.githubusercontent.com/luoye663/NotifyRelay/main/scripts/install.sh \
  -o install-notifyrelay.sh
sudo sh install-notifyrelay.sh
```

创建管理员后，可[启用内嵌节点](agents.md#内嵌节点)或按 [systemd 接入步骤](agents.md#systemd)启动同机 Agent。仅部署远端 Agent 时，使用[独立部署步骤](#独立部署-agent)。使用 `--version` 指定已发布的版本。原地升级会保留现有配置、数据库与主密钥。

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

3. 创建 `/etc/notifyrelay/notifyrelay.env`，属主设为 `root:notifyrelay`，权限设为 `0640`。示例仅监听回环地址，请在本机完成初始化。若改为监听非回环地址，首次启动前用 `openssl rand -base64 32` 生成令牌，在文件中增加 `APP_SETUP_TOKEN=生成的令牌`。

```dotenv
APP_BIND=127.0.0.1:8080
APP_DATA_DIR=/var/lib/notifyrelay
APP_LOG_LEVEL=info
APP_LOG_FORMAT=json
APP_TIMEZONE=Asia/Shanghai
```

4. 启动服务并检查就绪状态。

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now notifyrelay
sudo systemctl status notifyrelay
curl --fail --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
```

5. 单进程部署可直接在控制台启用内嵌节点。使用独立节点时，创建 `notifyrelay-agent` 系统用户及同名组，安装 `notifyrelay-agent.service`。按 [systemd 接入步骤](agents.md#systemd)设置环境文件并启动 Agent。

## 独立部署 Agent

适用于已有主节点、需要在另一台机器增加投递出口或手机接入点的场景。远端只运行 `notifyd agent`，使用独立数据目录。主节点的数据库、`master.key` 和管理员初始化令牌留在主机上。

### 在主节点准备接入

1. 为面板配置 [HTTPS 反向代理](#反向代理nginx)，确保 `/api/agent/v3/connect` 支持 WebSocket 升级并透传子协议。远端须能访问面板的 WSS 地址和目标通知平台。两台机器保持时钟同步。
2. 在「节点管理」选择[节点组](agents.md#节点组怎么用)，点击组内的「添加节点」。填写名称、优先级和并发容量。投递到外部平台时勾选「外部投递」，接入手机时勾选「原生推送」并填写手机可达的地址。
3. 保存后复制弹窗中的「异地连接」和接入码两行。接入码只显示一次，有效期 10 分钟，每台 Agent 单独发码。接入码过期可在该节点的「管理」中重新发码。

只做外部投递时，Agent 主动连出，无需开放入站端口。手机接入使用独立的 [TCP 或 WSS 入口](#原生推送端口)。主从连接地址指向面板，手机推送地址指向提供推送服务的节点。

### 方式一 · 远端 Docker Compose

主节点使用 `latest` 时，在远端空目录中下载 [compose.agent.yaml](../compose.agent.yaml)。如果主节点已[固定镜像版本](#固定镜像版本可选)，请使用相同版本的配置和镜像。使用[本地构建镜像](#本地构建镜像)时直接复制对应分支的文件，跳过下载和拉取镜像。

```bash
curl -fsSL https://raw.githubusercontent.com/luoye663/NotifyRelay/main/compose.agent.yaml -o compose.agent.yaml
umask 077
touch .env
chmod 600 .env
```

将控制台提供的以下两行写入同目录的 `.env`，文件权限设为 `0600`。省略 `NOTIFYRELAY_VERSION` 时，独立 Agent 默认使用 `latest`。

```dotenv
AGENT_MASTER=wss://panel.example.com/api/agent/v3/connect
AGENT_JOIN_CODE=替换为该节点的一次性接入码
```

仅做外部投递时，删除 `compose.agent.yaml` 中的 `ports` 段，避免 Docker 预留推送端口。启动并查看日志。

```bash
docker compose -f compose.agent.yaml pull
docker compose -f compose.agent.yaml up -d agent
docker compose -f compose.agent.yaml logs --tail 30 agent
```

确认控制台显示节点在线后，从 `.env` 中只删除 `AGENT_JOIN_CODE` 一行。重新创建容器，确认可用已保存的身份连接。

```bash
docker compose -f compose.agent.yaml up -d agent
docker compose -f compose.agent.yaml ps
```

日常升级保持项目名和 `agent-data` 卷不变。该卷在容器内挂载到 `/data`，保存 `agent.identity` 和 `push.key`。执行 `down -v` 会删除这些身份文件。

### 方式二 · 远端二进制与 systemd

在远端按[手动安装二进制](#手动安装二进制linux-amd64)的第 1 步下载并校验同版本的 `notifyd`。跳过面板服务的安装。按需选择前台运行或 systemd 托管。

#### 前台运行

在 Bash 中将示例地址换成控制台提供的异地连接地址。输入接入码时只粘贴等号右侧的值。

```bash
export AGENT_MASTER=wss://panel.example.com/api/agent/v3/connect
read -rsp '输入一次性接入码 ' AGENT_JOIN_CODE
AGENT_JOIN_CODE="$AGENT_JOIN_CODE" notifyd agent --data-dir ./agent-data
unset AGENT_JOIN_CODE
```

确认在线后按 Ctrl+C 停止，使用 `notifyd agent --data-dir ./agent-data` 重新启动。后续启动使用相同的 `AGENT_MASTER` 和数据目录。

#### systemd 托管

长期运行可直接使用发布包中的 [notifyrelay-agent.service](../packaging/notifyrelay-agent.service)。以下命令用于首次安装，服务使用独立用户和 `/var/lib/notifyrelay-agent` 数据目录。服务文件引用了 `notifyrelay` 附加组，即使远端没有面板也要创建该组。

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

首次注册时在环境文件中填入控制台提供的 `AGENT_MASTER` 和 `AGENT_JOIN_CODE` 两行。若已在前台注册过该节点，先停止前台进程，将 `agent.identity` 和 `push.key` 迁入服务数据目录，属主设为 `notifyrelay-agent:notifyrelay-agent`、权限设为 `0600`，环境文件只需填写 `AGENT_MASTER`。

保存后启动服务并检查日志。

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now notifyrelay-agent
sudo journalctl -u notifyrelay-agent -n 30
```

上线后删除环境文件中的 `AGENT_JOIN_CODE` 一行，再执行 `sudo systemctl restart notifyrelay-agent`。

### 验证独立节点

1. 在「节点管理」确认节点在线、连接方式为 WSS。核对 Agent 启动日志中的 `master_fingerprint` 与控制台「管理」中的主节点签名公钥指纹。
2. 验证**外部投递**时，创建 [Fake 测试通道](getting-started.md#2-创建并测试通道)，把「执行节点组」设为新节点所在的组。点击「测试」，在投递详情核对执行节点和结果。要单独验证新节点，可先让它独占一个测试组。
3. 验证**原生推送**时，开启系统原生推送，在 NotifyRelay 通道的「授权推送节点组」中选中该组。手机刷新节点目录并连接该节点，再发送测试消息核对回执。

若节点未上线，先检查日志中的连接错误、面板域名与证书、V3 路径、接入码有效期及数据目录权限。节点在线但任务一直等待时，检查通道选组、「外部投递」开关、维护状态及组内可用名额。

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

- Docker Compose 默认发布 `26549:26549/tcp` 和 `127.0.0.1:26550:26550/tcp`，单进程由 `notifyrelay` 服务发布，双进程及远端部署由 `agent` 服务发布。旧的 `compose.push.yaml` 保留为空的兼容配置。升级时更新 Compose 文件并执行 `docker compose up -d`，使已存在的容器获得端口映射。
- 如宿主机端口已占用，在 `.env` 中设置 `NOTIFYRELAY_PUSH_PORT=36549` 并重建容器。对应的客户端地址可填 `push.example.org:36549`。容器内监听地址保持为 `0.0.0.0:26549`。Docker 即使在应用关闭推送时也会预留映射端口。
- Linux 直接部署通过 `APP_PUSH_BIND` 和 `APP_PUSH_WS_BIND` 指定本机地址。`APP_PUSH_MAX_CONNECTIONS` 控制两个端口共享的连接上限。修改进程参数需重启。
- `APP_PUSH_ENABLED` 提供主节点初始开关。后台保存后以数据库为准。公网地址按节点配置。配置示例见[配置参考](configuration.md#运行时设置)。
- 按需配置防火墙和 NAT。使用四层 TCP 转发时应原样透传 TLS，由 NotifyRelay 终止加密。代理空闲超时建议大于 1290 秒。控制台和 API 的 HTTP 反向代理保持原配置。HTTP 出站代理不参与设备连接。

### WSS 代理与 CDN

应用提供的 26550 是明文 WS 回源口，只允许受控的反向代理访问。默认 Docker 映射仅限宿主机回环地址，`.env` 中用 `NOTIFYRELAY_WS_PORT` 改宿主机端口。代理容器可通过同一私有网络连接 `agent:26550`，单进程配置使用 `notifyrelay:26550`。避免把不受信任的容器接入该网络。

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
# 单进程使用 docker compose ps -q notifyrelay，独立部署时指定 -f compose.agent.yaml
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
        expires off;
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $remote_addr;
    }
}
```

- 推荐开启 HTTP/2（`listen 443 ssl http2`），管理端 SSE 与常规 API 请求可复用同一连接。
- 将页面路径和查询参数原样转发给 notifyd。首页、`/index.html`、`/channels` 等页面以及 `/startup.js` 返回 `Cache-Control: no-store`。带哈希的 `/assets/` 资源可缓存一年，已移除的资源返回 `404` 和 `no-store`。
- 检查上层 Nginx 配置和 CDN 规则，避免用 `add_header Cache-Control` 等指令覆盖或追加缓存策略。若代理曾缓存旧入口或错误响应，升级时清除对应缓存。可用 `curl -I` 对比直连端口和公网域名下相同路径的响应头。
- 入口脚本加载失败时，控制台会重新获取脚本和页面一次。若仍失败，点击“重新加载”。已打开的控制台若在切换页面时提示资源加载失败，请保存当前工作后刷新页面。
- `Host`、`X-Forwarded-Proto` 和 `X-Forwarded-For` 需按示例覆盖为单值。使用 `$remote_addr` 传递客户端 IP，并限制 `8080` 端口仅允许受信任的反向代理访问。
