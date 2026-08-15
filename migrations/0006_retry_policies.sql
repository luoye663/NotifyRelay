CREATE TABLE retry_policies (
    id             TEXT PRIMARY KEY,
    policy_json    TEXT NOT NULL CHECK (json_valid(policy_json)),
    policy_hash    TEXT NOT NULL UNIQUE,
    active         INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0, 1)),
    created_at_ms  INTEGER NOT NULL
) STRICT;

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

-- The migration runner temporarily disables enforcement on its dedicated
-- connection so older SQLite versions accept this non-NULL REFERENCES column.
ALTER TABLE deliveries ADD COLUMN retry_policy_id TEXT NOT NULL
    DEFAULT 'legacy-v1' REFERENCES retry_policies(id);

CREATE INDEX idx_deliveries_retry_policy ON deliveries(retry_policy_id);
