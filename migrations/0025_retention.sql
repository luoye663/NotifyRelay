-- 清理按时间与 ID 翻页。活跃消息和未发布的摘要无需进入这两个索引。
CREATE INDEX idx_messages_retention ON messages(updated_at_ms,id)
    WHERE status IN ('completed','cancelled','no_route','aggregated','failed','partial');
CREATE INDEX idx_digest_retention ON digest_buckets(updated_at_ms,id)
    WHERE status IN ('flushed','cancelled');

-- 删除消息或投递时，外键检查和摘要保护查询需要沿引用方向反查。
CREATE INDEX idx_digest_items_message ON digest_bucket_items(message_id);
CREATE INDEX idx_digest_output ON digest_buckets(output_message_id) WHERE output_message_id IS NOT NULL;
CREATE INDEX idx_deliveries_replay ON deliveries(replay_of_delivery_id) WHERE replay_of_delivery_id IS NOT NULL;

-- 概览只显示最近的重试和死信。避免扫描成功历史及每次领取、成功时维护全量索引。
DROP INDEX idx_deliveries_dead;
CREATE INDEX idx_deliveries_dead ON deliveries(updated_at_ms DESC,id DESC)
    WHERE status IN ('dead','retry');
