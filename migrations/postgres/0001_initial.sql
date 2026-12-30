-- PostgreSQL 16+ 新库基线，对应 SQLite 0023。时间均为毫秒，开关保留 0/1 约束以共享查询。
CREATE TABLE schema_migrations (
    version       INTEGER PRIMARY KEY,
    name          TEXT NOT NULL,
    applied_at_ms BIGINT NOT NULL
);

-- 仅维护账号可写。升级开始时与迁移一起切换 generation，区分未提交、待回退和已恢复的数据库。
CREATE TABLE installation (
    id INTEGER PRIMARY KEY CHECK(id=1),
    instance_id UUID NOT NULL DEFAULT gen_random_uuid(),
    generation TEXT NOT NULL DEFAULT ''
);
INSERT INTO installation(id) VALUES (1);

CREATE TABLE app_settings (
    key           TEXT PRIMARY KEY,
    value_json    TEXT NOT NULL CHECK (value_json IS JSON),
    updated_at_ms BIGINT NOT NULL
);

CREATE TABLE admin_users (
    id                  TEXT PRIMARY KEY,
    username            TEXT NOT NULL COLLATE "C",
    password_hash       TEXT NOT NULL,
    enabled             INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    failed_login_count  INTEGER NOT NULL DEFAULT 0,
    locked_until_ms     BIGINT,
    last_login_at_ms    BIGINT,
    created_at_ms       BIGINT NOT NULL,
    updated_at_ms       BIGINT NOT NULL
);

CREATE UNIQUE INDEX ux_admin_username ON admin_users(lower(username));

CREATE TABLE admin_sessions (
    id               TEXT PRIMARY KEY,
    token_hash       BYTEA NOT NULL UNIQUE,
    user_id          TEXT NOT NULL REFERENCES admin_users(id) ON DELETE CASCADE,
    csrf_token_hash  BYTEA NOT NULL,
    ip_address       TEXT,
    user_agent       TEXT,
    created_at_ms    BIGINT NOT NULL,
    last_seen_at_ms  BIGINT NOT NULL,
    expires_at_ms    BIGINT NOT NULL
);
CREATE INDEX idx_admin_sessions_expiry ON admin_sessions(expires_at_ms);

CREATE TABLE api_tokens (
    id                         TEXT PRIMARY KEY,
    name                       TEXT NOT NULL,
    token_prefix               TEXT NOT NULL UNIQUE,
    token_hash                 BYTEA NOT NULL UNIQUE,
    enabled                    INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    scopes_json                TEXT NOT NULL DEFAULT '[]' CHECK (scopes_json IS JSON),
    allowed_channel_ids_json   TEXT NOT NULL DEFAULT '[]' CHECK (allowed_channel_ids_json IS JSON),
    default_route_key          TEXT,
    reject_if_no_route         INTEGER NOT NULL DEFAULT 0 CHECK (reject_if_no_route IN (0, 1)),
    rate_per_second            DOUBLE PRECISION NOT NULL DEFAULT 100 CHECK (rate_per_second > 0),
    burst                      INTEGER NOT NULL DEFAULT 200 CHECK (burst > 0),
    expires_at_ms              BIGINT,
    last_used_at_ms            BIGINT,
    created_at_ms              BIGINT NOT NULL,
    updated_at_ms              BIGINT NOT NULL,
    revoked_at_ms              BIGINT
);

CREATE TABLE channels (
    agent_groups JSON NOT NULL DEFAULT '["default"]' CHECK (json_array_length(agent_groups)>0),
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL,
    provider_type         TEXT NOT NULL,
    provider_schema_ver   INTEGER NOT NULL DEFAULT 1,
    enabled               INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    config_json           TEXT NOT NULL DEFAULT '{}' CHECK (config_json IS JSON),
    config_version        INTEGER NOT NULL DEFAULT 1,
    rate_per_second       DOUBLE PRECISION NOT NULL CHECK (rate_per_second > 0),
    burst                 INTEGER NOT NULL CHECK (burst > 0),
    max_concurrency       INTEGER NOT NULL DEFAULT 1 CHECK (max_concurrency BETWEEN 1 AND 64),
    timeout_ms            BIGINT NOT NULL DEFAULT 15000 CHECK (timeout_ms BETWEEN 1000 AND 120000),
    max_attempts          INTEGER NOT NULL DEFAULT 8 CHECK (max_attempts BETWEEN 1 AND 32),
    health_status         TEXT NOT NULL DEFAULT 'unknown'
                          CHECK (health_status IN ('unknown', 'healthy', 'degraded', 'error')),
    consecutive_failures  INTEGER NOT NULL DEFAULT 0,
    blocked_until_ms      BIGINT,
    last_test_at_ms       BIGINT,
    last_success_at_ms    BIGINT,
    last_error_at_ms      BIGINT,
    last_error_code       TEXT,
    last_error_message    TEXT,
    created_at_ms         BIGINT NOT NULL,
    updated_at_ms         BIGINT NOT NULL,
    archived_at_ms        BIGINT
);
CREATE INDEX idx_channels_provider ON channels(provider_type, enabled);

CREATE TABLE channel_secrets (
    channel_id       TEXT PRIMARY KEY REFERENCES channels(id) ON DELETE CASCADE,
    cipher_version   INTEGER NOT NULL,
    nonce            BYTEA NOT NULL,
    ciphertext       BYTEA NOT NULL,
    updated_at_ms    BIGINT NOT NULL
);

CREATE TABLE message_templates (
    variable_definitions_json TEXT NOT NULL DEFAULT '[]' CHECK (variable_definitions_json IS JSON),
    id                   TEXT PRIMARY KEY,
    name                 TEXT NOT NULL,
    provider_type        TEXT NOT NULL,
    format               TEXT NOT NULL,
    subject_template     TEXT,
    title_template       TEXT,
    body_template        TEXT NOT NULL,
    extra_template_json  TEXT NOT NULL DEFAULT '{}' CHECK (extra_template_json IS JSON),
    version              INTEGER NOT NULL DEFAULT 1,
    enabled              INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    is_builtin           INTEGER NOT NULL DEFAULT 0 CHECK (is_builtin IN (0, 1)),
    created_at_ms        BIGINT NOT NULL,
    updated_at_ms        BIGINT NOT NULL,
    archived_at_ms       BIGINT
);
CREATE INDEX idx_templates_provider ON message_templates(provider_type, enabled);

CREATE TABLE routing_rules (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    priority          INTEGER NOT NULL DEFAULT 100,
    enabled           INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    stop_on_match     INTEGER NOT NULL DEFAULT 0 CHECK (stop_on_match IN (0, 1)),
    match_json        TEXT NOT NULL CHECK (match_json IS JSON),
    created_at_ms     BIGINT NOT NULL,
    updated_at_ms     BIGINT NOT NULL
);
CREATE INDEX idx_routing_rules_order ON routing_rules(enabled, priority, created_at_ms);

CREATE TABLE routing_rule_targets (
    retired                  INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0,1)),
    id                       TEXT PRIMARY KEY,
    rule_id                  TEXT NOT NULL REFERENCES routing_rules(id) ON DELETE CASCADE,
    channel_id               TEXT NOT NULL REFERENCES channels(id),
    template_id              TEXT REFERENCES message_templates(id),
    enabled                  INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    delivery_mode            TEXT NOT NULL DEFAULT 'immediate'
                             CHECK (delivery_mode IN ('immediate', 'digest')),
    delivery_priority        INTEGER NOT NULL DEFAULT 0,
    aggregate_window_ms      BIGINT CHECK (aggregate_window_ms BETWEEN 1000 AND 3600000),
    aggregate_key_template   TEXT,
    aggregate_max_items      INTEGER NOT NULL DEFAULT 100 CHECK (aggregate_max_items BETWEEN 1 AND 1000),
    aggregate_overflow       TEXT NOT NULL DEFAULT 'count_only'
                             CHECK (aggregate_overflow IN ('count_only', 'drop_oldest_sample')),
    max_attempts_override    INTEGER CHECK (max_attempts_override BETWEEN 1 AND 32),
    created_at_ms            BIGINT NOT NULL,
    updated_at_ms            BIGINT NOT NULL
);
CREATE INDEX idx_rule_targets_rule ON routing_rule_targets(rule_id, enabled);
CREATE INDEX idx_rule_targets_channel ON routing_rule_targets(channel_id, enabled);

CREATE TABLE messages (
    token_name_snapshot   TEXT NOT NULL DEFAULT '',
    caller_ip             TEXT NOT NULL DEFAULT '',
    group_key             TEXT NOT NULL DEFAULT '',
    id                    TEXT PRIMARY KEY,
    api_token_id          TEXT REFERENCES api_tokens(id),
    request_id            TEXT NOT NULL,
    source                TEXT NOT NULL DEFAULT '',
    route_key             TEXT NOT NULL DEFAULT '',
    idempotency_key       TEXT,
    idempotency_hash      TEXT,
    title                 TEXT NOT NULL DEFAULT '',
    content               TEXT NOT NULL,
    content_format        TEXT NOT NULL DEFAULT 'text'
                          CHECK (content_format IN ('text', 'markdown')),
    level                 TEXT NOT NULL DEFAULT 'info'
                          CHECK (level IN ('debug', 'info', 'success', 'warning', 'error', 'critical')),
    url                   TEXT NOT NULL DEFAULT '',
    tags_json             TEXT NOT NULL DEFAULT '[]' CHECK (tags_json IS JSON),
    metadata_json         TEXT NOT NULL DEFAULT '{}' CHECK (metadata_json IS JSON),
    matched_rules_json    TEXT NOT NULL DEFAULT '[]' CHECK (matched_rules_json IS JSON),
    status                TEXT NOT NULL DEFAULT 'accepted'
                          CHECK (status IN ('accepted', 'routed', 'aggregated', 'no_route', 'completed', 'partial', 'failed', 'cancelled')),
    scheduled_at_ms       BIGINT NOT NULL,
    expires_at_ms         BIGINT,
    created_at_ms         BIGINT NOT NULL,
    updated_at_ms         BIGINT NOT NULL
);
-- 与控制台筛选一致，标题、正文和来源使用同一个全文索引。
ALTER TABLE messages ADD COLUMN search_terms tsvector GENERATED ALWAYS AS
    (to_tsvector('simple', title || ' ' || content || ' ' || source)) STORED;
CREATE INDEX idx_messages_search ON messages USING gin (search_terms);
CREATE UNIQUE INDEX ux_messages_token_idempotency
    ON messages(api_token_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
CREATE INDEX idx_messages_created ON messages(created_at_ms DESC, id DESC);
CREATE INDEX idx_messages_status_created ON messages(status, created_at_ms DESC);
CREATE INDEX idx_messages_route_key ON messages(route_key, created_at_ms DESC);

CREATE TABLE digest_buckets (
    id                    TEXT PRIMARY KEY,
    route_target_id       TEXT NOT NULL REFERENCES routing_rule_targets(id),
    channel_id            TEXT NOT NULL REFERENCES channels(id),
    template_id           TEXT REFERENCES message_templates(id),
    aggregation_key       TEXT NOT NULL,
    window_start_ms       BIGINT NOT NULL,
    window_end_ms         BIGINT NOT NULL,
    status                TEXT NOT NULL DEFAULT 'open'
                          CHECK (status IN ('open', 'processing', 'flushed', 'cancelled', 'error')),
    item_count            INTEGER NOT NULL DEFAULT 0,
    stored_count          INTEGER NOT NULL DEFAULT 0,
    dropped_count         INTEGER NOT NULL DEFAULT 0,
    max_items             INTEGER NOT NULL,
    output_message_id     TEXT REFERENCES messages(id),
    lease_owner           TEXT,
    lease_token           TEXT,
    lease_until_ms        BIGINT,
    last_error            TEXT,
    created_at_ms         BIGINT NOT NULL,
    updated_at_ms         BIGINT NOT NULL,
    UNIQUE(route_target_id, aggregation_key, window_start_ms)
);
CREATE INDEX idx_digest_due ON digest_buckets(status, window_end_ms);
CREATE INDEX idx_digest_lease ON digest_buckets(status, lease_until_ms);

CREATE TABLE digest_bucket_items (
    bucket_id       TEXT NOT NULL REFERENCES digest_buckets(id) ON DELETE CASCADE,
    message_id      TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    sequence_no     INTEGER NOT NULL,
    created_at_ms   BIGINT NOT NULL,
    PRIMARY KEY(bucket_id, message_id)
);
CREATE INDEX idx_digest_items_order ON digest_bucket_items(bucket_id, sequence_no);

CREATE TABLE retry_policies (
    id             TEXT PRIMARY KEY,
    policy_json    TEXT NOT NULL CHECK (policy_json IS JSON),
    policy_hash    TEXT NOT NULL UNIQUE,
    active         INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0, 1)),
    created_at_ms  BIGINT NOT NULL
);

CREATE UNIQUE INDEX idx_retry_policies_active
    ON retry_policies(active) WHERE active = 1;

INSERT INTO retry_policies(id, policy_json, policy_hash, active, created_at_ms)
VALUES (
    'legacy-v1',
    '{"backoff_seconds":[1,5,30,120,600,1800,3600,3600],"jitter_percent":30,"retry_network_errors":true,"retry_timeouts":true,"retry_response_read_errors":true,"retry_http_status_ranges":[{"from":408,"to":408},{"from":425,"to":425},{"from":429,"to":429},{"from":500,"to":599}],"respect_retry_after":true,"max_retry_after_seconds":86400,"circuit_breaker_enabled":true,"circuit_failure_threshold":5,"circuit_block_seconds":[30,60,120,300,900]}',
    '894a6032a7b8e97d077c4dcfb67be77757e6df9749c4f3e3e69b80b6d6eaaf0d',
    1,
    0
);

CREATE TABLE deliveries (
    retry_policy_id          TEXT NOT NULL DEFAULT 'legacy-v1' REFERENCES retry_policies(id),
    id                       TEXT PRIMARY KEY,
    message_id               TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    channel_id               TEXT NOT NULL REFERENCES channels(id),
    template_id              TEXT REFERENCES message_templates(id),
    kind                     TEXT NOT NULL DEFAULT 'normal'
                             CHECK (kind IN ('normal', 'test', 'system')),
    replay_of_delivery_id    TEXT REFERENCES deliveries(id),
    channel_name_snapshot    TEXT NOT NULL,
    provider_type_snapshot   TEXT NOT NULL,
    channel_config_version   INTEGER NOT NULL,
    template_version         INTEGER,
    status                   TEXT NOT NULL DEFAULT 'pending'
                             CHECK (status IN ('pending', 'processing', 'retry', 'succeeded', 'dead', 'cancelled', 'skipped')),
    priority                 INTEGER NOT NULL DEFAULT 0,
    rendered_payload_json    TEXT NOT NULL CHECK (rendered_payload_json IS JSON),
    payload_hash             TEXT NOT NULL,
    dedup_key                TEXT,
    attempt_count            INTEGER NOT NULL DEFAULT 0,
    max_attempts             INTEGER NOT NULL,
    available_at_ms          BIGINT NOT NULL,
    lease_owner              TEXT,
    lease_token              TEXT,
    lease_until_ms           BIGINT,
    first_attempt_at_ms      BIGINT,
    completed_at_ms          BIGINT,
    provider_message_id      TEXT,
    last_error_code          TEXT,
    last_error_message       TEXT,
    last_http_status         INTEGER,
    created_at_ms            BIGINT NOT NULL,
    updated_at_ms            BIGINT NOT NULL
);
CREATE INDEX idx_deliveries_due
    ON deliveries(status, available_at_ms, priority DESC, created_at_ms);
CREATE INDEX idx_deliveries_channel_due
    ON deliveries(channel_id, status, available_at_ms, priority DESC);
CREATE INDEX idx_deliveries_lease
    ON deliveries(status, lease_until_ms);
CREATE INDEX idx_deliveries_message ON deliveries(message_id);
CREATE INDEX idx_deliveries_dead ON deliveries(status, updated_at_ms DESC);

CREATE TABLE delivery_attempts (
    agent_id              TEXT NOT NULL DEFAULT '',
    provider_duration_ms  BIGINT,
    id                    TEXT PRIMARY KEY,
    delivery_id           TEXT NOT NULL REFERENCES deliveries(id) ON DELETE CASCADE,
    attempt_no            INTEGER NOT NULL,
    lease_token           TEXT NOT NULL,
    started_at_ms         BIGINT NOT NULL,
    finished_at_ms        BIGINT,
    duration_ms           BIGINT,
    outcome               TEXT NOT NULL DEFAULT 'running'
                          CHECK (outcome IN ('running', 'success', 'retry', 'permanent_failure', 'abandoned', 'cancelled')),
    retryable             INTEGER CHECK (retryable IN (0, 1)),
    retry_after_ms        BIGINT,
    http_status           INTEGER,
    provider_code         TEXT,
    provider_message_id   TEXT,
    error_message         TEXT,
    response_excerpt      TEXT,
    created_at_ms         BIGINT NOT NULL,
    UNIQUE(delivery_id, attempt_no)
);
CREATE INDEX idx_attempts_delivery ON delivery_attempts(delivery_id, attempt_no DESC);
CREATE INDEX idx_attempts_created ON delivery_attempts(created_at_ms DESC);

CREATE INDEX idx_deliveries_retry_policy ON deliveries(retry_policy_id);
CREATE INDEX idx_attempts_agent ON delivery_attempts(agent_id,started_at_ms) WHERE agent_id<>'';

CREATE TABLE audit_logs (
    id                TEXT PRIMARY KEY,
    actor_type        TEXT NOT NULL CHECK (actor_type IN ('admin', 'api_token', 'system')),
    actor_id          TEXT,
    action            TEXT NOT NULL,
    resource_type     TEXT NOT NULL,
    resource_id       TEXT,
    request_id        TEXT,
    ip_address        TEXT,
    summary_json      TEXT NOT NULL DEFAULT '{}' CHECK (summary_json IS JSON),
    created_at_ms     BIGINT NOT NULL
);
CREATE INDEX idx_audit_created ON audit_logs(created_at_ms DESC);
CREATE INDEX idx_audit_resource ON audit_logs(resource_type, resource_id, created_at_ms DESC);

CREATE TABLE message_digest_targets (
    message_id       TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    bucket_id        TEXT NOT NULL REFERENCES digest_buckets(id) ON DELETE CASCADE,
    route_target_id  TEXT NOT NULL REFERENCES routing_rule_targets(id),
    created_at_ms    BIGINT NOT NULL,
    PRIMARY KEY(message_id, route_target_id)
);
CREATE INDEX idx_message_digest_targets_bucket ON message_digest_targets(bucket_id);

CREATE TABLE runtime_metric_samples (
    sampled_at_ms      BIGINT PRIMARY KEY,
    memory_rss_bytes   BIGINT NOT NULL CHECK (memory_rss_bytes >= 0),
    memory_heap_bytes  BIGINT NOT NULL CHECK (memory_heap_bytes >= 0),
    cpu_percent        DOUBLE PRECISION NOT NULL CHECK (cpu_percent >= 0 AND cpu_percent <= 100),
    gc_cycles          BIGINT NOT NULL CHECK (gc_cycles >= 0),
    gc_pause_ns        BIGINT NOT NULL CHECK (gc_pause_ns >= 0)
);

CREATE TABLE admin_token_vaults (
    user_id               TEXT PRIMARY KEY REFERENCES admin_users(id) ON DELETE CASCADE,
    cipher_version        INTEGER NOT NULL,
    public_key            BYTEA NOT NULL,
    encrypted_private_key BYTEA NOT NULL,
    nonce                 BYTEA NOT NULL,
    kdf_salt              BYTEA NOT NULL,
    kdf_params            TEXT NOT NULL,
    created_at_ms         BIGINT NOT NULL,
    updated_at_ms         BIGINT NOT NULL
);

CREATE TABLE api_token_secrets (
    token_id              TEXT PRIMARY KEY REFERENCES api_tokens(id) ON DELETE CASCADE,
    cipher_version        INTEGER NOT NULL,
    ephemeral_public_key  BYTEA NOT NULL,
    nonce                 BYTEA NOT NULL,
    ciphertext            BYTEA NOT NULL,
    updated_at_ms         BIGINT NOT NULL
);

-- 仅索引待领取任务。按调度顺序读取足量候选后即可停止，不再对整条队列排序。
CREATE INDEX idx_deliveries_claim
    ON deliveries(channel_id, priority DESC, available_at_ms, created_at_ms)
    WHERE status IN ('pending','retry') AND attempt_count < max_attempts;

CREATE INDEX idx_deliveries_test_claim
    ON deliveries(channel_id, priority DESC, available_at_ms, created_at_ms)
    WHERE kind='test' AND status IN ('pending','retry') AND attempt_count < max_attempts;

-- 只有迁移时建立的空行可以初始化身份。行丢失或密文损坏时必须恢复备份。
CREATE TABLE push_tls_identity (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    cipher_version INTEGER, nonce BYTEA, ciphertext BYTEA,
    CHECK ((cipher_version IS NULL AND nonce IS NULL AND ciphertext IS NULL)
        OR (cipher_version IS NOT NULL AND nonce IS NOT NULL AND ciphertext IS NOT NULL))
);
INSERT INTO push_tls_identity(id) VALUES(1);

-- 短 ID 停用后仍归原通道所有，防止旧脚本将消息发到重新占用该 ID 的通道。
CREATE TABLE channel_short_ids (
    short_id   TEXT PRIMARY KEY CHECK (length(short_id) BETWEEN 1 AND 64 AND short_id !~ '[^A-Za-z0-9_-]'),
    channel_id TEXT NOT NULL REFERENCES channels(id),
    active     INTEGER NOT NULL CHECK (active IN (0, 1))
);
CREATE UNIQUE INDEX idx_channel_active_short_id ON channel_short_ids(channel_id) WHERE active = 1;

-- 按创建时间聚合状态，避免读取消息正文和投递载荷。
CREATE INDEX idx_deliveries_created_status ON deliveries(created_at_ms, status);
CREATE INDEX idx_messages_external_created_status ON messages(created_at_ms, status)
    WHERE api_token_id IS NOT NULL;

CREATE TABLE agent_groups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    strategy TEXT NOT NULL DEFAULT 'capacity' CHECK (strategy IN ('capacity','latency')),
    proxy TEXT NOT NULL DEFAULT ''
);
INSERT INTO agent_groups(id,name) VALUES ('default','Default group');
CREATE TABLE agents (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES agent_groups(id),
    name TEXT NOT NULL UNIQUE,
    config TEXT NOT NULL CHECK(config IS JSON),
    join_hash BYTEA UNIQUE,
    join_until BIGINT,
    token_hash BYTEA UNIQUE,
    auth_public_key BYTEA CHECK(length(auth_public_key)=1952),
    node_type TEXT NOT NULL DEFAULT 'standalone'
        CHECK (node_type='standalone' OR (node_type='embedded' AND id='EMBEDDED000000000000000000')),
    embedded_enabled INTEGER NOT NULL DEFAULT 0
        CHECK (embedded_enabled IN (0,1) AND (embedded_enabled=0 OR node_type='embedded')),
    spki TEXT
);
CREATE UNIQUE INDEX idx_agent_auth_key ON agents(auth_public_key) WHERE auth_public_key IS NOT NULL;
CREATE TABLE agent_identity (
    id INTEGER PRIMARY KEY CHECK(id=1),
    cipher_version INTEGER NOT NULL,
    nonce BYTEA NOT NULL,
    ciphertext BYTEA NOT NULL
);
CREATE TABLE route_canvas_nodes (
    rule_id    TEXT UNIQUE REFERENCES routing_rules(id) ON DELETE CASCADE,
    node_id    TEXT UNIQUE,
    channel_id TEXT REFERENCES channels(id) ON DELETE CASCADE,
    x          DOUBLE PRECISION NOT NULL,
    y          DOUBLE PRECISION NOT NULL,
    CHECK ((rule_id IS NULL) = (node_id IS NOT NULL)),
    CHECK ((node_id IS NULL) = (channel_id IS NULL))
);
CREATE INDEX idx_canvas_channel ON route_canvas_nodes(channel_id);

CREATE TABLE route_canvas_target_nodes (
    target_id TEXT PRIMARY KEY REFERENCES routing_rule_targets(id) ON DELETE CASCADE,
    node_id   TEXT NOT NULL REFERENCES route_canvas_nodes(node_id) ON DELETE CASCADE
);
CREATE INDEX idx_canvas_target_node ON route_canvas_target_nodes(node_id);


CREATE INDEX idx_messages_expires
    ON messages(expires_at_ms) WHERE expires_at_ms IS NOT NULL;

CREATE INDEX idx_deliveries_test_due
    ON deliveries(channel_id, status, available_at_ms, priority DESC, created_at_ms)
    WHERE kind = 'test';

CREATE TABLE push_devices (
    id TEXT PRIMARY KEY,
    channel_id TEXT NOT NULL UNIQUE REFERENCES channels(id) ON DELETE CASCADE,
    cipher_version INTEGER NOT NULL, nonce BYTEA NOT NULL, ciphertext BYTEA NOT NULL,
    pair_until_ms BIGINT,
    last_connected_ms BIGINT NOT NULL DEFAULT 0, last_activity_ms BIGINT NOT NULL DEFAULT 0,
    last_offline_ms BIGINT NOT NULL DEFAULT 0, last_transport TEXT NOT NULL DEFAULT '', last_network TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '', os TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '',
    paired_at_ms BIGINT,
    CHECK ((pair_until_ms IS NULL) <> (paired_at_ms IS NULL))
);

-- 入队时冻结接收方。定时任务、过期租约和死信重放均不能越过解绑边界。
CREATE TABLE push_targets (
    delivery_id TEXT PRIMARY KEY REFERENCES deliveries(id) ON DELETE CASCADE,
    device_id TEXT NOT NULL
);

CREATE TABLE push_inbox (
    seq BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
    delivery_id TEXT NOT NULL UNIQUE REFERENCES push_targets(delivery_id) ON DELETE CASCADE,
    device_id TEXT NOT NULL,
    enqueued_ms BIGINT NOT NULL, expires_ms BIGINT NOT NULL,
    ack_ms BIGINT, read_ms BIGINT, cancelled INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX push_pending ON push_inbox(device_id,seq) WHERE ack_ms IS NULL AND cancelled=0;
CREATE INDEX push_expiry ON push_inbox(expires_ms);

-- 各通道独立维护计数，一次批量语句只按通道更新差额。避免不同消费者争用同一个计数行。
CREATE TABLE channel_queue_counts (
    channel_id TEXT PRIMARY KEY REFERENCES channels(id) ON DELETE CASCADE,
    pending_retry_count BIGINT NOT NULL DEFAULT 0 CHECK (pending_retry_count >= 0)
);
CREATE VIEW delivery_queue_counters AS
    SELECT 1 AS id, coalesce(sum(pending_retry_count), 0)::bigint AS pending_retry_count
    FROM channel_queue_counts;

CREATE FUNCTION queue_counts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO channel_queue_counts AS c(channel_id,pending_retry_count)
        SELECT channel_id,count(*) FROM added WHERE status IN ('pending','retry')
        GROUP BY channel_id ORDER BY channel_id
        ON CONFLICT(channel_id) DO UPDATE
            SET pending_retry_count=c.pending_retry_count+excluded.pending_retry_count;
    ELSIF TG_OP = 'DELETE' THEN
        UPDATE channel_queue_counts c SET pending_retry_count=c.pending_retry_count-b.n
        FROM (SELECT channel_id,count(*) AS n FROM removed
              WHERE status IN ('pending','retry') GROUP BY channel_id) b
        WHERE c.channel_id=b.channel_id;
    ELSE
        -- 直接写入 processing/dead 的记录随后也可能转入 retry。
        INSERT INTO channel_queue_counts AS c(channel_id,pending_retry_count)
        SELECT channel_id,0 FROM added WHERE status IN ('pending','retry')
        GROUP BY channel_id ORDER BY channel_id ON CONFLICT DO NOTHING;
        UPDATE channel_queue_counts c SET pending_retry_count=c.pending_retry_count+b.n
        FROM (SELECT channel_id,sum(delta) AS n FROM (
                  SELECT channel_id,1 AS delta FROM added WHERE status IN ('pending','retry')
                  UNION ALL
                  SELECT channel_id,-1 FROM removed WHERE status IN ('pending','retry')
              ) changes GROUP BY channel_id HAVING sum(delta)<>0) b
        WHERE c.channel_id=b.channel_id;
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER count_insert AFTER INSERT ON deliveries REFERENCING NEW TABLE AS added
    FOR EACH STATEMENT EXECUTE FUNCTION queue_counts();
CREATE TRIGGER count_update AFTER UPDATE ON deliveries REFERENCING NEW TABLE AS added OLD TABLE AS removed
    FOR EACH STATEMENT EXECUTE FUNCTION queue_counts();
CREATE TRIGGER count_delete AFTER DELETE ON deliveries REFERENCING OLD TABLE AS removed
    FOR EACH STATEMENT EXECUTE FUNCTION queue_counts();

-- 重放沿用首次入队时的设备，不能把旧消息发给新绑定的设备。
CREATE FUNCTION capture_target() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target TEXT;
BEGIN
    IF NEW.replay_of_delivery_id IS NULL THEN
        SELECT id INTO STRICT target FROM push_devices
        WHERE channel_id=NEW.channel_id AND paired_at_ms IS NOT NULL FOR SHARE;
    ELSE
        SELECT device_id INTO STRICT target FROM push_targets WHERE delivery_id=NEW.replay_of_delivery_id;
    END IF;
    INSERT INTO push_targets(delivery_id,device_id) VALUES(NEW.id,target);
    RETURN NULL;
END $$;
CREATE TRIGGER push_capture AFTER INSERT ON deliveries
    FOR EACH ROW WHEN (NEW.provider_type_snapshot='notifyrelay') EXECUTE FUNCTION capture_target();

CREATE FUNCTION enqueue_inbox() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target TEXT;
DECLARE revoked INTEGER;
BEGIN
    SELECT device_id INTO STRICT target FROM push_targets WHERE delivery_id=NEW.id;
    -- 序列按分配顺序递增，事务却可能逆序提交。先锁定同一设备再分配序号，
    -- 使按 seq 翻页的长连接不会跳过尚未提交的推送，同时与解绑操作互斥。
    PERFORM 1 FROM push_devices WHERE id=target FOR UPDATE;
    revoked := CASE WHEN FOUND THEN 0 ELSE 1 END;
    INSERT INTO push_inbox(delivery_id,device_id,enqueued_ms,expires_ms,cancelled)
    SELECT NEW.id,target,NEW.completed_at_ms,
           least(NEW.completed_at_ms+604800000,m.expires_at_ms),revoked
    FROM messages m WHERE m.id=NEW.message_id;
    IF NOT FOUND THEN RAISE EXCEPTION 'missing push message'; END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER push_enqueue AFTER UPDATE OF status ON deliveries
    FOR EACH ROW WHEN (NEW.provider_type_snapshot='notifyrelay' AND NEW.status='succeeded' AND OLD.status='processing')
    EXECUTE FUNCTION enqueue_inbox();

CREATE FUNCTION cancel_device() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE push_inbox SET cancelled=1 WHERE device_id=OLD.id AND ack_ms IS NULL AND cancelled=0;
    UPDATE digest_buckets SET status='cancelled',lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL
        WHERE channel_id=OLD.channel_id AND status IN ('open','processing','error');
    RETURN NULL;
END $$;
CREATE TRIGGER push_unbind AFTER DELETE ON push_devices
    FOR EACH ROW WHEN (OLD.paired_at_ms IS NOT NULL) EXECUTE FUNCTION cancel_device();

CREATE FUNCTION archive_device() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM push_devices WHERE channel_id=NEW.id;
    RETURN NULL;
END $$;
CREATE TRIGGER push_archive AFTER UPDATE OF archived_at_ms ON channels
    FOR EACH ROW WHEN (NEW.provider_type='notifyrelay' AND NEW.archived_at_ms IS NOT NULL)
    EXECUTE FUNCTION archive_device();
