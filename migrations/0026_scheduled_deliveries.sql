-- 全局对账只关心待领任务。按时间读取到期区间，不再维护执行中和终态的索引项。
DROP INDEX idx_deliveries_due;
CREATE INDEX idx_deliveries_due ON deliveries(available_at_ms)
    WHERE status IN ('pending','retry') AND attempt_count < max_attempts;

-- 同一投递的尝试记录可以沿 UNIQUE(delivery_id,attempt_no) 反向读取。
DROP INDEX idx_attempts_delivery;
