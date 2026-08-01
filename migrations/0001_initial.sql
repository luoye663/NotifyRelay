CREATE TABLE schema_migrations (
    version       INTEGER PRIMARY KEY,
    name          TEXT NOT NULL,
    applied_at_ms INTEGER NOT NULL
) STRICT;

CREATE TABLE app_settings (
    key           TEXT PRIMARY KEY,
    value_json    TEXT NOT NULL CHECK (json_valid(value_json)),
    updated_at_ms INTEGER NOT NULL
) STRICT;

CREATE TABLE admin_users (
    id                  TEXT PRIMARY KEY,
    username            TEXT NOT NULL COLLATE NOCASE UNIQUE,
    password_hash       TEXT NOT NULL,
    enabled             INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    failed_login_count  INTEGER NOT NULL DEFAULT 0,
    locked_until_ms     INTEGER,
    last_login_at_ms    INTEGER,
    created_at_ms       INTEGER NOT NULL,
    updated_at_ms       INTEGER NOT NULL
) STRICT;

CREATE TABLE admin_sessions (
    id               TEXT PRIMARY KEY,
    token_hash       BLOB NOT NULL UNIQUE,
    user_id          TEXT NOT NULL REFERENCES admin_users(id) ON DELETE CASCADE,
    csrf_token_hash  BLOB NOT NULL,
    ip_address       TEXT,
    user_agent       TEXT,
    created_at_ms    INTEGER NOT NULL,
    last_seen_at_ms  INTEGER NOT NULL,
    expires_at_ms    INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_admin_sessions_expiry ON admin_sessions(expires_at_ms);

CREATE TABLE api_tokens (
    id                         TEXT PRIMARY KEY,
    name                       TEXT NOT NULL,
    token_prefix               TEXT NOT NULL UNIQUE,
    token_hash                 BLOB NOT NULL UNIQUE,
    enabled                    INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    scopes_json                TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(scopes_json)),
    allowed_channel_ids_json   TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(allowed_channel_ids_json)),
    default_route_key          TEXT,
    reject_if_no_route         INTEGER NOT NULL DEFAULT 0 CHECK (reject_if_no_route IN (0, 1)),
    rate_per_second            REAL NOT NULL DEFAULT 100 CHECK (rate_per_second > 0),
    burst                      INTEGER NOT NULL DEFAULT 200 CHECK (burst > 0),
    expires_at_ms              INTEGER,
    last_used_at_ms            INTEGER,
    created_at_ms              INTEGER NOT NULL,
    updated_at_ms              INTEGER NOT NULL,
    revoked_at_ms              INTEGER
) STRICT;

CREATE TABLE channels (
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL,
    provider_type         TEXT NOT NULL,
    provider_schema_ver   INTEGER NOT NULL DEFAULT 1,
    enabled               INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    config_json           TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(config_json)),
    config_version        INTEGER NOT NULL DEFAULT 1,
    rate_per_second       REAL NOT NULL CHECK (rate_per_second > 0),
    burst                 INTEGER NOT NULL CHECK (burst > 0),
    max_concurrency       INTEGER NOT NULL DEFAULT 1 CHECK (max_concurrency BETWEEN 1 AND 64),
    timeout_ms            INTEGER NOT NULL DEFAULT 15000 CHECK (timeout_ms BETWEEN 1000 AND 120000),
    max_attempts          INTEGER NOT NULL DEFAULT 8 CHECK (max_attempts BETWEEN 1 AND 32),
    health_status         TEXT NOT NULL DEFAULT 'unknown'
                          CHECK (health_status IN ('unknown', 'healthy', 'degraded', 'error')),
    consecutive_failures  INTEGER NOT NULL DEFAULT 0,
    blocked_until_ms      INTEGER,
    last_test_at_ms       INTEGER,
    last_success_at_ms    INTEGER,
    last_error_at_ms      INTEGER,
    last_error_code       TEXT,
    last_error_message    TEXT,
    created_at_ms         INTEGER NOT NULL,
    updated_at_ms         INTEGER NOT NULL,
    archived_at_ms        INTEGER
) STRICT;
CREATE INDEX idx_channels_provider ON channels(provider_type, enabled);

CREATE TABLE channel_secrets (
    channel_id       TEXT PRIMARY KEY REFERENCES channels(id) ON DELETE CASCADE,
    cipher_version   INTEGER NOT NULL,
    nonce            BLOB NOT NULL,
    ciphertext       BLOB NOT NULL,
    updated_at_ms    INTEGER NOT NULL
) STRICT;

CREATE TABLE message_templates (
    id                   TEXT PRIMARY KEY,
    name                 TEXT NOT NULL,
    provider_type        TEXT NOT NULL,
    format               TEXT NOT NULL,
    subject_template     TEXT,
    title_template       TEXT,
    body_template        TEXT NOT NULL,
    extra_template_json  TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(extra_template_json)),
    version              INTEGER NOT NULL DEFAULT 1,
    enabled              INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    is_builtin           INTEGER NOT NULL DEFAULT 0 CHECK (is_builtin IN (0, 1)),
    created_at_ms        INTEGER NOT NULL,
    updated_at_ms        INTEGER NOT NULL,
    archived_at_ms       INTEGER
) STRICT;
CREATE INDEX idx_templates_provider ON message_templates(provider_type, enabled);

CREATE TABLE routing_rules (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    priority          INTEGER NOT NULL DEFAULT 100,
    enabled           INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    stop_on_match     INTEGER NOT NULL DEFAULT 0 CHECK (stop_on_match IN (0, 1)),
    match_json        TEXT NOT NULL CHECK (json_valid(match_json)),
    created_at_ms     INTEGER NOT NULL,
    updated_at_ms     INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_routing_rules_order ON routing_rules(enabled, priority, created_at_ms);

CREATE TABLE routing_rule_targets (
    id                       TEXT PRIMARY KEY,
    rule_id                  TEXT NOT NULL REFERENCES routing_rules(id) ON DELETE CASCADE,
    channel_id               TEXT NOT NULL REFERENCES channels(id),
    template_id              TEXT REFERENCES message_templates(id),
    enabled                  INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    delivery_mode            TEXT NOT NULL DEFAULT 'immediate'
                             CHECK (delivery_mode IN ('immediate', 'digest')),
    delivery_priority        INTEGER NOT NULL DEFAULT 0,
    aggregate_window_ms      INTEGER CHECK (aggregate_window_ms BETWEEN 1000 AND 3600000),
    aggregate_key_template   TEXT,
    aggregate_max_items      INTEGER NOT NULL DEFAULT 100 CHECK (aggregate_max_items BETWEEN 1 AND 1000),
    aggregate_overflow       TEXT NOT NULL DEFAULT 'count_only'
                             CHECK (aggregate_overflow IN ('count_only', 'drop_oldest_sample')),
    max_attempts_override    INTEGER CHECK (max_attempts_override BETWEEN 1 AND 32),
    created_at_ms            INTEGER NOT NULL,
    updated_at_ms            INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_rule_targets_rule ON routing_rule_targets(rule_id, enabled);
CREATE INDEX idx_rule_targets_channel ON routing_rule_targets(channel_id, enabled);

CREATE TABLE messages (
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
    tags_json             TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tags_json)),
    metadata_json         TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(metadata_json)),
    matched_rules_json    TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(matched_rules_json)),
    status                TEXT NOT NULL DEFAULT 'accepted'
                          CHECK (status IN ('accepted', 'routed', 'aggregated', 'no_route', 'completed', 'partial', 'failed', 'cancelled')),
    scheduled_at_ms       INTEGER NOT NULL,
    expires_at_ms         INTEGER,
    created_at_ms         INTEGER NOT NULL,
    updated_at_ms         INTEGER NOT NULL
) STRICT;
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
    window_start_ms       INTEGER NOT NULL,
    window_end_ms         INTEGER NOT NULL,
    status                TEXT NOT NULL DEFAULT 'open'
                          CHECK (status IN ('open', 'processing', 'flushed', 'cancelled', 'error')),
    item_count            INTEGER NOT NULL DEFAULT 0,
    stored_count          INTEGER NOT NULL DEFAULT 0,
    dropped_count         INTEGER NOT NULL DEFAULT 0,
    max_items             INTEGER NOT NULL,
    output_message_id     TEXT REFERENCES messages(id),
    lease_owner           TEXT,
    lease_token           TEXT,
    lease_until_ms        INTEGER,
    last_error            TEXT,
    created_at_ms         INTEGER NOT NULL,
    updated_at_ms         INTEGER NOT NULL,
    UNIQUE(route_target_id, aggregation_key, window_start_ms)
) STRICT;
CREATE INDEX idx_digest_due ON digest_buckets(status, window_end_ms);
CREATE INDEX idx_digest_lease ON digest_buckets(status, lease_until_ms);

CREATE TABLE digest_bucket_items (
    bucket_id       TEXT NOT NULL REFERENCES digest_buckets(id) ON DELETE CASCADE,
    message_id      TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    sequence_no     INTEGER NOT NULL,
    created_at_ms   INTEGER NOT NULL,
    PRIMARY KEY(bucket_id, message_id)
) STRICT;
CREATE INDEX idx_digest_items_order ON digest_bucket_items(bucket_id, sequence_no);

CREATE TABLE deliveries (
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
    rendered_payload_json    TEXT NOT NULL CHECK (json_valid(rendered_payload_json)),
    payload_hash             TEXT NOT NULL,
    dedup_key                TEXT,
    attempt_count            INTEGER NOT NULL DEFAULT 0,
    max_attempts             INTEGER NOT NULL,
    available_at_ms          INTEGER NOT NULL,
    lease_owner              TEXT,
    lease_token              TEXT,
    lease_until_ms           INTEGER,
    first_attempt_at_ms      INTEGER,
    completed_at_ms          INTEGER,
    provider_message_id      TEXT,
    last_error_code          TEXT,
    last_error_message       TEXT,
    last_http_status         INTEGER,
    created_at_ms            INTEGER NOT NULL,
    updated_at_ms            INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_deliveries_due
    ON deliveries(status, available_at_ms, priority DESC, created_at_ms);
CREATE INDEX idx_deliveries_channel_due
    ON deliveries(channel_id, status, available_at_ms, priority DESC);
CREATE INDEX idx_deliveries_lease
    ON deliveries(status, lease_until_ms);
CREATE INDEX idx_deliveries_message ON deliveries(message_id);
CREATE INDEX idx_deliveries_dead ON deliveries(status, updated_at_ms DESC);

CREATE TABLE delivery_attempts (
    id                    TEXT PRIMARY KEY,
    delivery_id           TEXT NOT NULL REFERENCES deliveries(id) ON DELETE CASCADE,
    attempt_no            INTEGER NOT NULL,
    lease_token           TEXT NOT NULL,
    started_at_ms         INTEGER NOT NULL,
    finished_at_ms        INTEGER,
    duration_ms           INTEGER,
    outcome               TEXT NOT NULL DEFAULT 'running'
                          CHECK (outcome IN ('running', 'success', 'retry', 'permanent_failure', 'abandoned', 'cancelled')),
    retryable             INTEGER CHECK (retryable IN (0, 1)),
    retry_after_ms        INTEGER,
    http_status           INTEGER,
    provider_code         TEXT,
    provider_message_id   TEXT,
    error_message         TEXT,
    response_excerpt      TEXT,
    created_at_ms         INTEGER NOT NULL,
    UNIQUE(delivery_id, attempt_no)
) STRICT;
CREATE INDEX idx_attempts_delivery ON delivery_attempts(delivery_id, attempt_no DESC);
CREATE INDEX idx_attempts_created ON delivery_attempts(created_at_ms DESC);

CREATE TABLE audit_logs (
    id                TEXT PRIMARY KEY,
    actor_type        TEXT NOT NULL CHECK (actor_type IN ('admin', 'api_token', 'system')),
    actor_id          TEXT,
    action            TEXT NOT NULL,
    resource_type     TEXT NOT NULL,
    resource_id       TEXT,
    request_id        TEXT,
    ip_address        TEXT,
    summary_json      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(summary_json)),
    created_at_ms     INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_audit_created ON audit_logs(created_at_ms DESC);
CREATE INDEX idx_audit_resource ON audit_logs(resource_type, resource_id, created_at_ms DESC);

CREATE VIRTUAL TABLE messages_fts USING fts5(
    title,
    content,
    source,
    content='messages',
    content_rowid='rowid',
    tokenize='unicode61'
);

CREATE TRIGGER messages_fts_ai AFTER INSERT ON messages BEGIN
    INSERT INTO messages_fts(rowid, title, content, source)
    VALUES (new.rowid, new.title, new.content, new.source);
END;

CREATE TRIGGER messages_fts_ad AFTER DELETE ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, title, content, source)
    VALUES ('delete', old.rowid, old.title, old.content, old.source);
END;

CREATE TRIGGER messages_fts_au AFTER UPDATE OF title, content, source ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, title, content, source)
    VALUES ('delete', old.rowid, old.title, old.content, old.source);
    INSERT INTO messages_fts(rowid, title, content, source)
    VALUES (new.rowid, new.title, new.content, new.source);
END;
