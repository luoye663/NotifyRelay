# 部署和管理 Agent

同一份 `notifyd` 二进制包含两个命令。主节点运行 `notifyd serve`，负责控制台、业务 API、路由、模板、SQLite 和队列。每个出口运行 `notifyd agent`，主动连到主节点，按授权执行外部投递或接入手机。单机也运行这两个进程。Agent 使用独立的数据目录，不需要主数据库和 `master.key`。

## 同机接入

### Docker Compose

使用当前版本的 [compose.yaml](../compose.yaml) 和 [.env.example](../.env.example)。按[部署指南](deployment.md)生成初始化令牌后，先运行面板。

```bash
docker compose up -d notifyrelay
```

1. 打开控制台创建管理员，从 `.env` 删除 `APP_SETUP_TOKEN`，执行 `docker compose up -d notifyrelay`。
2. 在「节点管理 → 默认组 → 添加节点」填写名称，勾选「外部投递」，保存。复制弹窗中完整的 `AGENT_JOIN_CODE=...` 替换 `.env` 中对应的行。接入码只显示一次，有效期 10 分钟。
3. 执行 `docker compose up -d agent`，在「节点管理」刷新，确认节点在线。删除 `.env` 中的接入码，再次执行 `docker compose up -d agent`。容器重新创建后会用已保存的长期令牌连接。
4. 新建 Fake 通道，执行节点组选「默认组」，点击测试。打开投递详情，检查执行节点、总耗时和平台调用耗时。

两个容器共享 `agent-socket` 卷。主节点向其中写入套接字，Agent 只读挂载该卷。两个数据卷 `notifyrelay-data` 和 `agent-data` 分别保存主节点和 Agent 的状态。

在尚未发布的开发分支上，可在仓库根目录执行以下命令构建本地镜像。两种角色使用同一标签。后续每次执行 Compose 启动命令时都加上 `--pull never`，避免拉取其他版本。

```bash
docker build -t ghcr.io/luoye663/notifyrelay:distributed-dev .
# 在 .env 中设置 NOTIFYRELAY_VERSION=distributed-dev
docker compose up -d --pull never notifyrelay
# 完成发码并配置 AGENT_JOIN_CODE 后
docker compose up -d --pull never agent
```

### 二进制

在两个终端中使用同一用户和工作目录。第一条命令只监听回环地址，适合本机开发。主节点启动后，按上一节步骤在控制台发码。

```bash
mkdir -p -m 700 ./data
APP_AGENT_SOCKET="$PWD/data/agent.sock" ./dist/notifyd serve --bind 127.0.0.1:8080 --data-dir ./data
```

```bash
read -rsp '输入一次性接入码 ' AGENT_JOIN_CODE
export AGENT_JOIN_CODE
AGENT_MASTER="unix://$PWD/data/agent.sock" ./dist/notifyd agent --data-dir ./agent-data
```

确认上线后停止第二个进程，执行 `unset AGENT_JOIN_CODE`，用相同的 `AGENT_MASTER` 和数据目录重新启动 Agent。生产环境建议使用不同系统用户，套接字放在仅两者可访问的运行目录中。

### systemd

[安装脚本](../scripts/install.sh)安装两个服务。主节点创建 `/run/notifyrelay/agent.sock`。在控制台发码后编辑 `/etc/notifyrelay/agent.env`，保留 `AGENT_MASTER=unix:///run/notifyrelay/agent.sock` 并填入接入码。执行以下命令。

```bash
sudo systemctl enable --now notifyrelay-agent
sudo journalctl -u notifyrelay-agent -n 30
```

确认在线后清除接入码，再执行 `sudo systemctl restart notifyrelay-agent`。升级时同步更新两个服务及二进制。

## 异地接入

主节点先配置 [HTTPS 反向代理](deployment.md#反向代理nginx)，为 `/api/agent/v1/connect` 透传 WebSocket 升级和授权头。不同主机保持系统时钟同步。在「节点管理」创建区域组和节点，每台机器使用自己的接入码和数据目录。

将 [compose.agent.yaml](../compose.agent.yaml) 放到异地机器的独立目录，准备权限为 0600 的 `.env`。替换示例域名、版本和接入码。

```dotenv
NOTIFYRELAY_VERSION=distributed-dev
AGENT_MASTER=wss://panel.example.com/api/agent/v1/connect
AGENT_JOIN_CODE=替换为接入码
```

确保异地机器已有相同版本的镜像，然后启动。

```bash
docker compose -f compose.agent.yaml up -d --pull never
docker compose -f compose.agent.yaml logs --tail 30 agent
```

上线后清除接入码并重新执行启动命令。仅外部投递的节点只需能够出站访问面板和目标平台，可移除 Compose 的 `ports` 段。提供手机接入时按需发布 [TCP 或 WSS](deployment.md#原生推送端口)。

## 调度和故障处理

- 一个外部通道指定一个执行组。先在组内选数值最小的可用优先级，再取剩余容量最大的节点。主用节点全部忙时等待空位。主用离线、进入维护或关闭投递能力时才选择备用层级。节点容量限制跨通道并发，通道仍保留自己的速率、并发和重试限制。
- 整组不可用时任务留在主节点等待，不增加尝试次数。已过期的消息会取消。执行期间连接中断且结果未知时，任务保留至租约到期，再按重试策略恢复。平台可能已经收到请求，建议 Webhook 接收端按稳定的业务 ID 去重。
- HTTP 投递按节点、组、全局依次查找代理。选择「直连」会停止继承。每个 Provider 保留自己的目标校验，SMTP 直接连接。代理地址以执行节点的网络为准，例如节点上的 `127.0.0.1` 指该节点所在的网络环境。
- 一个原生通道可授权多个组。手机从面板获取授权目录，在每个可达组中优先选主用层级，再比较手机到节点的连接耗时与节点到面板的往返耗时之和。可手动固定节点。手机 TLS 终止在 Agent，设备认证、心跳、离线收件箱和回执由主节点处理。主从断链会中断该节点的手机会话。
- 维护模式暂停新任务和新设备接入，允许已有设备继续连接。需要立即中断时再点击「断开」，持有有效凭据的进程会自动重连。「吊销」同时废止接入码和长期令牌。「重新发码」会断开旧连接，需在目标机器配置新码并重启。
- 主节点仅持久化接入码和令牌的摘要。节点数据目录中的 `agent.token` 和 `push.key` 属于该节点，限制读取权限，勿在多机复用。主节点单独备份数据库和主密钥。丢失节点数据时重新发码，已绑定手机刷新目录后核对新指纹。
- Agent 会在执行期间接触任务正文及该通道所需的明文凭据。只将受信任的主机加入执行组。节点失陷时立即吊销节点并轮换受影响的通道凭据。

「节点管理」每 10 秒刷新在线状态、版本、主从 RTT、执行名额、设备数及近 24 小时已完成尝试的成功率。积压统计包含该组关联通道的待执行和待重试任务。一个原生通道可以关联多个组，跨组数值可能重复。排查问题时将节点 RTT、投递尝试总耗时和 Provider 调用耗时分开看。
