CREATE TABLE agent_groups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    proxy TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO agent_groups(id,name) VALUES ('default','默认组');
CREATE TABLE agents (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES agent_groups(id),
    name TEXT NOT NULL UNIQUE,
    config TEXT NOT NULL CHECK(json_valid(config)),
    join_hash BLOB UNIQUE,
    join_until INTEGER,
    token_hash BLOB UNIQUE,
    spki TEXT
) STRICT;
ALTER TABLE channels ADD COLUMN agent_groups TEXT NOT NULL DEFAULT '["default"]'
    CHECK(json_valid(agent_groups) AND json_array_length(agent_groups)>0);
ALTER TABLE delivery_attempts ADD COLUMN agent_id TEXT NOT NULL DEFAULT '';
ALTER TABLE delivery_attempts ADD COLUMN provider_duration_ms INTEGER;
CREATE INDEX idx_attempts_agent ON delivery_attempts(agent_id,started_at_ms) WHERE agent_id<>'';
