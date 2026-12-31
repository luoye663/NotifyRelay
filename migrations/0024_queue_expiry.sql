-- 终态历史无需参与调度。重放使消息恢复为 routed，自动重新进入索引。
DROP INDEX idx_messages_expires;
CREATE INDEX idx_messages_expires ON messages(expires_at_ms,id)
    WHERE expires_at_ms IS NOT NULL AND status IN ('accepted','routed');
