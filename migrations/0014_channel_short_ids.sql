-- 短 ID 停用后仍归原通道所有，防止旧脚本将消息发到重新占用该 ID 的通道。
CREATE TABLE channel_short_ids (
    short_id   TEXT PRIMARY KEY CHECK (length(short_id) BETWEEN 1 AND 64 AND short_id NOT GLOB '*[^A-Za-z0-9_-]*'),
    channel_id TEXT NOT NULL REFERENCES channels(id),
    active     INTEGER NOT NULL CHECK (active IN (0, 1))
) STRICT;
CREATE UNIQUE INDEX idx_channel_active_short_id ON channel_short_ids(channel_id) WHERE active = 1;
