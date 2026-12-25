-- 按创建时间聚合状态，避免读取消息正文和投递载荷。
CREATE INDEX idx_deliveries_created_status ON deliveries(created_at_ms, status);
CREATE INDEX idx_messages_external_created_status ON messages(created_at_ms, status)
    WHERE api_token_id IS NOT NULL;
