# PostgreSQL 部署与恢复

[返回首页](../README.md) · [配置参考](configuration.md#数据库) · [运维指南](operations.md) · [在线更新](web-update.md)

## 选择后端

每个部署运行一个主服务，选择一份数据库。内嵌节点和独立 Agent 均可用，独立 Agent 无需数据库凭据。

| 场景 | 建议 |
|---|---|
| 单机、小规模或少量活跃通道 | 默认 SQLite。数据保存在本地，直接备份和恢复文件 |
| 多个通道持续并发投递，或已有 PostgreSQL 运维环境 | PostgreSQL 16+。不同通道可以并行写回，需维护服务端、连接权限和备份工具 |

主服务和数据库优先部署在低延迟网络内。单通道支持并发发送，每批写回提交后才能复用并发名额。写回并补领通常要三轮数据库往返，写回后通道已无待领任务时可省一轮。跨地域部署时仍需计入网络延迟。建议按实际通道数、数据库往返延迟和消息大小压测，参见[积压投递对照](performance-results/dual-backend.md#积压投递)。

切换 `APP_DB_DRIVER` 会打开另一份数据。首次选择 PostgreSQL 时从空库初始化，已有 SQLite 数据不会自动导入。保留已有数据的部署应沿用原驱动、数据库和主密钥。

## 准备数据库

使用独立的 UTF-8 数据库和直连可写主库的固定地址。主服务使用会话级咨询锁，不能使用事务级或语句级连接池代理。每个数据库只允许一个主服务。数据库锁连接丢失后主服务会停机，排除故障后再启动。

建议将日常业务与维护权限分开。以下示例在数据库管理员的 `psql` 会话中执行。`\password` 交互设置密码，避免把口令写进 SQL 历史。

```sql
CREATE ROLE nr_owner LOGIN;
CREATE ROLE nr_runtime LOGIN;
\password nr_owner
\password nr_runtime
CREATE DATABASE notifyrelay ENCODING 'UTF8' TEMPLATE template0;
REVOKE ALL ON DATABASE notifyrelay FROM PUBLIC;
GRANT CONNECT, CREATE ON DATABASE notifyrelay TO nr_owner;
GRANT CONNECT ON DATABASE notifyrelay TO nr_runtime;
```

- `nr_owner` 在首次启动时创建并持有 `notifyrelay` schema，负责迁移、授权、备份、升级标记及恢复。保留数据库级 `CREATE` 权限，以便回退时重命名并重建 schema。应用账号无需超级用户或 `CREATEDB` 权限。
- `nr_runtime` 启动后获得该 schema 的使用权、业务表读写权和序列使用权，对 `installation` 与 `schema_migrations` 只有查询权。请勿向该角色授予维护角色成员资格，也不要给其他用户在应用 schema 中创建对象的权限。
- 单账号部署可以只提供 `nr_owner` 连接，此时业务连接也具有维护权限。应用 schema 中只放 NotifyRelay 对象，其他应用请使用独立的数据库或 schema。

### 连接文件

每个文件只写一行完整 URL，无引号、无变量名。对用户名、密码中的特殊字符做 URL 百分号编码，例如 `@` 写成 `%40`。两个 URL 必须使用相同的主机、端口和数据库名。远程连接要求 `sslmode=verify-full`，证书须匹配主机名。默认使用系统 CA，私有 CA 请在两个 URL 中指定 `sslrootcert`。

```text
postgresql://nr_runtime:PASSWORD@db.example.org:5432/notifyrelay?sslmode=verify-full
postgresql://nr_owner:PASSWORD@db.example.org:5432/notifyrelay?sslmode=verify-full
```

第一行写入 `database.url`，第二行写入 `maintenance.url`。只允许单个地址。可选参数有 `sslmode`、`sslrootcert`、`sslcert`、`sslkey`、`connect_timeout`、`port` 和 Unix 套接字目录 `host`。仅本机回环或 Unix 套接字允许 `sslmode=disable`，例如 `postgres://nr_runtime@/notifyrelay?host=/var/run/postgresql&sslmode=disable`。容器内的 `127.0.0.1` 指向该容器自身。

## Docker Compose

按[部署指南](deployment.md#快速部署docker-compose)准备基础配置和初始化令牌，在第一次启动前加入同版本的 [compose.postgres.yaml](../compose.postgres.yaml)。此文件连接已有数据库，只为主服务挂载凭据。下列命令假设基础文件名为 `compose.yaml`，如直接使用仓库单进程文件，请替换为 `compose.single.yaml`。

1. 创建私有目录 `.env.postgres/`，写入上面的两个文件。Linux 默认容器用户是 `65532:65532`，请让该用户能读文件并进入目录。建议目录 `0700`、文件 `0600`，由服务用户持有。自定义目录可设置 `NOTIFYRELAY_POSTGRES_CONFIG_DIR`。
2. 在项目 `.env` 加入下面的配置。单账号部署省略维护文件变量。私有 CA 文件也可放在该目录，URL 追加 `&sslrootcert=/run/notifyrelay-postgres/ca.crt`。
3. 保持 `COMPOSE_FILE` 生效，后续拉取镜像、升级、重建和停机都使用同一组合。

```dotenv
COMPOSE_FILE=compose.yaml:compose.postgres.yaml
APP_DATABASE_MAINTENANCE_URL_FILE=/run/notifyrelay-postgres/maintenance.url
APP_DB_MAX_OPEN_CONNS=20
```

```bash
docker compose config --quiet
docker compose up -d
docker compose logs --tail=100 notifyrelay
docker compose exec notifyrelay /app/notifyd doctor --full
```

叠加配置默认使用 `ghcr.io/luoye663/notifyrelay:latest-pg16`，固定版本时会在 `NOTIFYRELAY_VERSION` 后追加 `-pg16`。使用其他主版本或单架构标签时，以 `NOTIFYRELAY_POSTGRES_IMAGE` 指定完整镜像名。发布前也可从源码构建，选择提供相应客户端包的 Alpine 基础镜像。

```bash
docker build --target postgres --build-arg PG_MAJOR=16 -t notifyrelay:local-pg16 .
```

本地镜像请设置 `NOTIFYRELAY_POSTGRES_IMAGE=notifyrelay:local-pg16`，启动时使用 `docker compose up -d --pull never`，双进程部署需先准备好独立 Agent 镜像。默认标准镜像不含 PostgreSQL 客户端。

## Linux 二进制

将以下配置放进主服务环境文件，交互执行运维命令时也要加载同一组变量。保留原有初始化令牌和主密钥配置。

```bash
export APP_DATA_DIR=/var/lib/notifyrelay
export APP_DB_DRIVER=postgres
export APP_DATABASE_URL_FILE=/etc/notifyrelay/database.url
export APP_DATABASE_MAINTENANCE_URL_FILE=/etc/notifyrelay/maintenance.url

# 可在首次启动前检查并执行迁移，serve 也会自动迁移。
notifyd migrate status
notifyd migrate up
notifyd doctor --full
notifyd serve --bind 127.0.0.1:8080
```

主服务运行期间允许 `migrate status`、`doctor` 和在线备份，手动 `migrate up` 需先停服。业务连接默认语句超时 30 秒，锁等待超时 5 秒。

业务池按需建立连接，`APP_DB_MAX_OPEN_CONNS` 默认 20。`APP_DB_MAX_IDLE_CONNS` 未设置时取 20 和最大连接数中的较小值。高峰过后会保留已准备好常用语句的连接，连续空闲 5 分钟后释放。根据实际并发和服务端 `max_connections` 调整上限，为主服务锁连接、维护连接、备份工具和监控留出余量。参见[连接池排查](operations.md#postgresql-连接池)。

旧部署显式设置了 `APP_DB_MAX_IDLE_CONNS=5` 时，升级后仍保留该值。要启用自动值，请从运行环境移除该变量并重启主服务。Compose 部署还要更新 [compose.postgres.yaml](../compose.postgres.yaml)，移除 `.env` 中的显式值并执行 `docker compose up -d`，让主服务容器取得新配置。

## 持续写入与检查点

如果 HTTP 接入和投递写回同时出现周期性的延迟峰值，先对照[连接池等待](operations.md#postgresql-连接池)、数据库磁盘延迟和检查点日志。在相同负载下，间隔几分钟执行两次下列查询。确认 `stats_reset` 未变，计算 `wal_bytes` 和 `wal_fpi` 的增量。两者分别表示整个集群新增的 WAL 字节数和完整页镜像数。参见 [PostgreSQL 统计视图](https://www.postgresql.org/docs/16/monitoring-stats.html#MONITORING-PG-STAT-WAL-VIEW)。

```sql
SELECT clock_timestamp(), stats_reset, wal_bytes, wal_fpi, wal_buffers_full,
       current_setting('max_wal_size') AS max_wal_size,
       current_setting('wal_compression') AS wal_compression
FROM pg_stat_wal;
```

延迟升高时，可由数据库管理员连接应用数据库，多次采样 [`pg_stat_activity`](https://www.postgresql.org/docs/16/monitoring-stats.html#MONITORING-PG-STAT-ACTIVITY-VIEW)。下列查询只汇总等待类型和进程数，不读取业务 SQL。

```sql
SELECT statement_timestamp() AS sampled_at, backend_type, wait_event_type,
       wait_event, count(*) AS sessions
FROM pg_stat_activity
WHERE (datname = current_database() AND application_name = 'notifyrelay'
       AND state = 'active' AND wait_event IS NOT NULL)
   OR (backend_type = 'checkpointer' AND wait_event_type = 'IO')
GROUP BY backend_type, wait_event_type, wait_event
ORDER BY sessions DESC;
```

业务连接的 `IO / WALSync` 表示等待 WAL 持久化。`WALWrite` 要结合等待类型判断，`IO` 表示等待写文件，`LWLock` 表示等待 WAL 缓冲区写出。检查点进程的 `IO / DataFileSync` 表示等待数据文件持久化。将采样时间与请求延迟、磁盘队列和检查点日志对齐，区分写盘等待和事务锁竞争。

- 日志中反复出现 `checkpoints are occurring too frequently` 时，先核对是否有批量导入等临时负载。如果持续写入导致检查点过密，可在测试实例逐步增大 [`max_wal_size`](https://www.postgresql.org/docs/16/runtime-config-wal.html#GUC-MAX-WAL-SIZE)，同时比较请求 P99、WAL 写入量和故障恢复用时。这个值是软限制，实际占用还受归档和复制进度影响。
- 完整页镜像较多、数据库 CPU 有余量时，可单独对照 [`wal_compression`](https://www.postgresql.org/docs/16/runtime-config-wal.html#GUC-WAL-COMPRESSION)。保持 `fsync`、`synchronous_commit`、`full_page_writes` 开启。参见[本项目的持续写入对照](performance-results/dual-backend.md#postgresql-检查点和-wal)。
- 检查点参数由 PostgreSQL 管理员或云服务维护。主服务不修改集群设置。共享集群还需评估其他业务的写入量和恢复要求。

### 后端写回与磁盘排队

若出现周期性的磁盘写入高峰，且慢请求大多与 WAL 等待重叠，可在测试库对照 [`backend_flush_after`](https://www.postgresql.org/docs/16/runtime-config-resource.html#GUC-BACKEND-FLUSH-AFTER)。该值控制每个数据库后端写入多少数据后提示内核开始写回，默认 0 禁用提示。通过 [`pg_stat_io`](https://www.postgresql.org/docs/16/monitoring-stats.html#MONITORING-PG-STAT-IO-VIEW) 观察 `client backend` 对 `relation` 的 `writes` 和 `writebacks` 增量，同时对照磁盘排队、P99、P99.9 和 CPU。

在[本机 16 轮对照](performance-results/dual-backend.md#postgresql-后端写回)中，阈值从 0 调至 512 KiB 后，两档 WAL 上限下的接入 P99.9 均降至约 50 ms，数据库 CPU 用时增加约 2%。当工作集大于 `shared_buffers` 且能放进系统页缓存时，额外的写回可能降低性能。部分平台不支持这种提示。

在隔离环境中，可用 [`ALTER ROLE … IN DATABASE`](https://www.postgresql.org/docs/16/sql-alterrole.html) 将试验限定到一个账号和数据库。先记录已有设置。下面以原先没有这项专用设置的 `nr_runtime` 为例，由管理员执行。每次调整只对新会话生效，重建业务连接后，以该账号新建连接执行 `SHOW backend_flush_after` 核对。

```sql
ALTER ROLE nr_runtime IN DATABASE notifyrelay SET backend_flush_after = '512kB';
```

完成对照后，移除这项设置并重新建立业务连接。

```sql
ALTER ROLE nr_runtime IN DATABASE notifyrelay RESET backend_flush_after;
```

## 在线备份

安装与服务端**主版本相同**的 `pg_dump` 和 `pg_restore`，并确保在主服务的 `PATH` 中可直接执行。工具缺失或版本不符时服务仍可运行，控制台会禁用备份和在线安装。安装工具后重启主服务。

在「系统设置 → 维护与备份」创建备份并二次验证密码。任务在后台运行，同一时间只接收一个任务。关闭页面后任务继续，重启服务会取消正在运行的任务。列表显示数据目录 `backups/` 下的归档，结果写入审计日志。使用命令行时，请执行运行版本的程序。

```bash
archive="$APP_DATA_DIR/backups/notifyrelay-$(date -u +%Y%m%dT%H%M%S).dump"
notifyd backup create --output "$archive"
notifyd backup verify "$archive"
```

请将以下文件成对转移到安全的独立存储，限制对业务消息和凭据的访问。

| 文件 | 内容 |
|---|---|
| `*.dump` | `pg_dump` 自定义格式，包含 `notifyrelay` schema 内的结构、数据和序列 |
| `*.dump.json` | 同一快照的实例 ID、代次、迁移版本、消息和投递及收件箱计数、服务端主版本与归档 SHA-256 |

[pg_dump](https://www.postgresql.org/docs/16/app-pgdump.html) 使用与清单相同的事务快照，业务可继续写入。创建时读取并解压归档、计算摘要，使用同目录硬链接排他发布两个 `0600` 文件。备份卷需支持硬链接。`backup verify` 重新读取归档并与清单比对，离线运行时只需要文件和 `pg_restore`。校验不能替代定期在隔离库做恢复演练。请只恢复可信来源的备份。

**另存匹配的 `master.key` 或 `APP_MASTER_KEY`**，同时保管两份连接文件和独立 Agent 的身份文件。归档不含这些材料、数据库角色、集群配置、其他 schema 或物理 WAL。需要时间点恢复时，请另外配置数据库服务端的备份策略。

## 离线恢复

1. 停止主服务和其他写入端，保留当前数据、`updates/` 和主密钥。选取匹配程序版本及主密钥的可信归档，执行 `notifyd backup verify "$archive"`。恢复历史快照会丢失此后的变更。
2. 按前文准备一个新数据库，使用 [pg_restore](https://www.postgresql.org/docs/16/app-pgrestore.html) 的 `--single-transaction` 让所有还原操作一起提交。确保没有 `notifyrelay` schema。使用维护账号，在运行 `pg_restore` 的主机上设置连接参数。下例使用 `PGPASSFILE` 指向权限为 `0600` 的 libpq 口令文件。`pg_restore` 不读取 `APP_DATABASE_URL_FILE`。
3. 将两份应用连接文件都指向恢复目标，使用匹配版本的 `notifyd migrate up` 恢复业务授权。核对 `doctor --full` 及清单中的关键计数，恢复匹配的主密钥后再启动。

```bash
export PGHOST=db.example.org PGPORT=5432 PGDATABASE=notifyrelay_restore PGUSER=nr_owner
export PGSSLMODE=verify-full PGSSLROOTCERT=system PGPASSFILE=/secure/pgpass
pg_restore --dbname="$PGDATABASE" --no-owner --no-privileges --exit-on-error --single-transaction "$archive"
psql -X -v ON_ERROR_STOP=1 -c 'SELECT (SELECT count(*) FROM notifyrelay.messages) AS messages, (SELECT count(*) FROM notifyrelay.deliveries) AS deliveries, (SELECT count(*) FROM notifyrelay.push_inbox) AS inbox'
```

先在隔离环境核对消息、设备绑定、未确认推送及待投递任务。恢复到过去的时间点可能重复投递或还原已撤销的凭据。确认 `/readyz` 返回 200，测试通道正常后再恢复外部访问。

## 升级和容量

[Grafana 升级指南](https://grafana.com/docs/grafana/latest/upgrade-guide/upgrade-v11.0/)建议升级前备份数据库，[GitLab 回退指南](https://docs.gitlab.com/update/package/downgrade/)要求使用与目标版本匹配的备份来撤销结构变更。NotifyRelay 的[控制台在线升级](web-update.md)在旧进程停写后调用该版本的备份命令。正常停机时间包含归档与校验、迁移及就绪检查。只在失败且试运行已写入数据库时还原全量数据。

主服务启动时按顺序执行尚未应用的迁移。历史记录较多时，索引构建会增加升级停机时间，建议先在备份副本上测量迁移耗时和磁盘占用。参见[百万条历史数据升级演练](performance-results/dual-backend.md#旧库升级与通道管理)。

| 迁移 | 结构变化 |
|---|---|
| [0002](../migrations/postgres/0002_queue_indexes.sql) | 收窄过期、租约和发送尝试索引 |
| [0003](../migrations/postgres/0003_retention.sql) | 为历史清理和外键反查建立索引 |
| [0004](../migrations/postgres/0004_active_deliveries.sql) | 限定活跃任务索引 |
| [0005](../migrations/postgres/0005_channel_history.sql) | 增加通道历史分页索引，移除发送尝试的创建时间索引 |
| [0006](../migrations/postgres/0006_delivery_expiry.sql) | 增加可空的有效期字段，重建待领取任务索引 |
| [0007](../migrations/postgres/0007_channel_discovery.sql) | 对账改用通道计数，移除会导致[突发积压全量排序](performance-results/dual-backend.md#空队列后的突发积压)的全局到期索引 |

| 中断时点 | 启动器的处理 |
|---|---|
| 备份失败，或迁移事务尚未提交 | 核对原库后启动旧程序 |
| 迁移事务已提交，新版尚未通过就绪检查并提交成功标记 | 校验归档、隔离失败版本、恢复快照并验证，再启动旧程序 |
| 新版已提交数据库成功标记，本地日志尚未写完 | 补记成功状态并启动新版，保留新数据 |

- 本地卷保留密钥、更新包、升级日志、归档和清单。下载前会按压缩包大小、最大程序大小和两倍应用数据量估算可用空间。备份最长 30 分钟，试运行最长 120 秒，自动恢复最长 60 分钟。
- PostgreSQL 端需为失败版本、恢复副本、索引重建和 WAL 预留空间。失败版本保留为 `notifyrelay_failed_<本次标记>`，不在后续应用备份范围内。隔离时会撤销非所有者对该 schema 的直接授权。使用双账号时，由维护账号排查失败版本。确认恢复成功、排障结束、没有外部依赖并妥善归档后，由数据库管理员清理对应隔离 schema。
- 恢复中断时保持连接目标、数据目录及程序不变，排除空间或权限故障后重启原启动器。若出现身份、版本或摘要不匹配，保留现场并按离线恢复流程处理。
- `doctor --full` 检查应用读写、迁移、关键数据、队列计数和无效索引。物理完整性、数据库所在磁盘、WAL 和复制状态由 PostgreSQL 运维系统监测。控制台剩余空间对应主服务本地数据卷。
