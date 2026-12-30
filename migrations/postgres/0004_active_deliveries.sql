-- 全局核对只按到期时间查待领记录，按优先级领取已有独立的部分索引。
-- 每条投递从待发转为执行、成功时不再反复写入历史状态。
DROP INDEX idx_deliveries_due;
CREATE INDEX idx_deliveries_due ON deliveries(available_at_ms)
    WHERE status IN ('pending','retry') AND attempt_count<max_attempts;

-- 通道调度按状态查第一个有效时间，队列监控还需要计入执行中的投递。
DROP INDEX idx_deliveries_channel_due;
CREATE INDEX idx_deliveries_channel_due ON deliveries(channel_id,status,available_at_ms)
    WHERE status IN ('pending','retry','processing');
