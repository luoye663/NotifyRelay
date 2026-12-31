-- 终态消息和投递会保留一段时间，调度时只关心仍可能到期的消息和有效租约。
DROP INDEX idx_messages_expires;
CREATE INDEX idx_messages_expires ON messages(expires_at_ms)
    WHERE expires_at_ms IS NOT NULL AND status IN ('accepted','routed');

DROP INDEX idx_deliveries_lease;
CREATE INDEX idx_deliveries_lease ON deliveries(lease_until_ms)
    WHERE status='processing';

-- 概览取最近的死信和重试。成功路径无需在每次领取和写回时维护此索引。
DROP INDEX idx_deliveries_dead;
CREATE INDEX idx_deliveries_dead ON deliveries(updated_at_ms DESC, id DESC)
    WHERE status IN ('dead','retry');

-- UNIQUE(delivery_id, attempt_no) 已支持查询一条投递的尝试历史。
-- 批量写回只匹配运行中的尝试，避免随历史记录增加反复扫描整张表。
DROP INDEX idx_attempts_delivery;
CREATE INDEX idx_attempts_running ON delivery_attempts(delivery_id)
    WHERE outcome='running';
