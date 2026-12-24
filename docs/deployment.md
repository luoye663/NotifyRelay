# 部署指南

[返回首页](../README.md) · [配置参考](configuration.md) · [首次推送](getting-started.md) · [升级与恢复](operations.md)

选择一种方式部署。同一数据目录只运行一个实例，使用支持文件锁的本地磁盘。对外服务时通过 HTTPS 反向代理访问控制台和 API。

## Docker Compose

镜像 `ghcr.io/luoye663/notifyrelay` 支持 `linux/amd64` 和 `linux/arm64`，以非 root 用户运行，数据持久化在 `/data`。

首次部署会创建新的 `.env`。已有实例请按[升级流程](operations.md)操作。

1. 在空目录中下载 Compose 配置和环境变量示例。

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
docker compose up -d
curl --fail --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
```

Compose 默认将 HTTP 映射到宿主机 `127.0.0.1:8080`，并发布 `26549/tcp`，应用默认关闭[原生推送](#原生推送端口)。镜像标签默认为 `latest`。生产环境建议在 `.env` 中将 `NOTIFYRELAY_VERSION` 固定为具体版本（如 `1.2.3`）。

### 查看日志、更新和停机

```bash
# 查看日志
docker compose logs -f --tail=200 notifyrelay

# 更新版本（修改 .env 中的 NOTIFYRELAY_VERSION 后执行）
docker compose pull && docker compose up -d

# 停止服务（保留 notifyrelay-data 数据卷）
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

使用 `--version` 指定已发布的版本。原地升级会保留现有配置、数据库与主密钥。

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
  -p 26549:26549/tcp \
  -e APP_BIND=0.0.0.0:8080 \
  -e APP_DATA_DIR=/data \
  -e APP_SETUP_TOKEN \
  -v notifyrelay-data:/data \
  ghcr.io/luoye663/notifyrelay:latest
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

## 原生推送端口

**NRP/2 强制使用 TLS。** 首次启用时自动生成服务器身份和自签名证书。手机扫码获取受信任的服务器公钥指纹。可直接填写 IP，无需域名、证书文件或在手机安装 CA。控制台和发送 API 仍需单独配置 HTTPS。

从开发版 NRP/1 升级时，请同步更新服务端和客户端，旧配对码、联调工具状态文件及明文连接均不兼容。已绑定的测试设备需在控制台解绑，移除本机旧绑定后重新扫码。解绑会取消原设备未收消息，移除本机绑定会清空本地收件箱。

1. 在控制台进入 **系统设置 → 服务端推送端口**，打开「启用客户端推送」。
2. 填写手机能访问的「客户端连接地址」，例如 `push.example.org:26549`。填写真实的外部端口，不含协议和路径。IPv6 使用 `[地址]:端口`。
3. 点击「保存系统设置」，确认状态为「正在监听」和「TLS 加密已启用」。页面显示公钥指纹和证书到期时间。保存后立即生效，无需重启。重复保存或仅修改客户端连接地址不会断开已有会话。新地址只写入之后生成的配对码，已配对设备仍使用原地址。

关闭开关并保存后，服务释放 TCP 监听端口，断开现有连接并停止签发二维码。设备绑定仍保留，启用的通道会继续入箱，恢复连接后补发有效期内的消息。需要暂停接收新任务时请另行停用通道。

### 端口映射和配置优先级

- Docker Compose 默认发布 `26549:26549/tcp`，使用 `compose.yaml` 即可。旧的 `compose.push.yaml` 保留为空的兼容配置。升级时更新 Compose 文件并执行 `docker compose up -d`，使已存在的容器获得端口映射。
- 如宿主机端口已占用，在 `.env` 中设置 `NOTIFYRELAY_PUSH_PORT=36549` 并重建容器。对应的客户端地址可填 `push.example.org:36549`。容器内监听地址保持为 `0.0.0.0:26549`。Docker 即使在应用关闭推送时也会预留映射端口。
- Linux 直接部署可通过 `APP_PUSH_BIND` 指定本机地址。进程参数 `APP_PUSH_MAX_CONNECTIONS` 控制连接上限。修改这两项需重启进程。
- `APP_PUSH_ENABLED` 和 `APP_PUSH_PUBLIC_ADDR` 提供初始值。后台保存后，数据库中的开关和地址优先，重启保留。配置示例见[配置参考](configuration.md#运行时设置)。
- 按需配置防火墙和 NAT。使用四层 TCP 转发时应原样透传 TLS，由 NotifyRelay 终止加密。代理空闲超时建议大于 1290 秒。控制台和 API 的 HTTP 反向代理保持原配置。HTTP 出站代理不参与设备连接。

### 证书与备份

推送证书有效期 365 天，服务启动时和运行期间每小时检查一次，剩余 30 天内自动用同一私钥续签。已连接设备保持在线，新连接使用更新后的证书。容器重建时保留数据卷，迁移主机时[恢复数据库及配套主密钥](operations.md#在线备份)。

出现证书异常时先核对两端时间，比较手机设置中保存的公钥指纹和可信控制台的指纹。服务身份损坏或主密钥不匹配时，检查服务端日志并恢复原备份。只在明确确认更换服务器身份后重新配对。

### 检查监听状态

系统设置显示进程实际监听状态。管理 API `GET /api/admin/v1/settings` 中，`push_enabled` 是已保存的开关，`push_listening` 是当前监听状态。加载身份后，`push_server_spki_sha256` 和 `push_certificate_expires_at` 分别返回公钥指纹和到期时间（Unix 毫秒）。启用时遇到端口冲突会拒绝本次保存并保留原设置。若进程重启时端口被占用，管理服务仍可访问，排除冲突后重新保存即可恢复。

Docker 发布端口与应用监听相互独立。关闭推送时，容器内没有推送监听，客户端无法建立 NRP/2 会话。使用 `docker-proxy` 的主机可能先完成 TCP 握手再关闭连接，单看端口探测结果无法判断服务是否可用。可在 Linux 宿主机检查容器网络命名空间中的实际监听情况。

```bash
pid=$(docker inspect -f '{{.State.Pid}}' "$(docker compose ps -q notifyrelay)")
sudo nsenter --target "$pid" --net ss -ltn 'sport = :26549'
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

    # 4. 页面与 API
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
