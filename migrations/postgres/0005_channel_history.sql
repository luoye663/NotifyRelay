-- 发送尝试按投递或节点查询，历史清理随投递级联删除。
DROP INDEX idx_attempts_created;

-- 让历史较少的通道也能直接定位。只需对同一毫秒内的投递按 ID 补充排序。
CREATE INDEX idx_deliveries_channel_created ON deliveries(channel_id,created_at_ms);
