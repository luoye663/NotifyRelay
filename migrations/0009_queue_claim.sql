-- 仅索引待领取任务。按调度顺序读取足量候选后即可停止，不再对整条队列排序。
CREATE INDEX idx_deliveries_claim
    ON deliveries(channel_id, priority DESC, available_at_ms, created_at_ms)
    WHERE status IN ('pending','retry') AND attempt_count < max_attempts;

CREATE INDEX idx_deliveries_test_claim
    ON deliveries(channel_id, priority DESC, available_at_ms, created_at_ms)
    WHERE kind='test' AND status IN ('pending','retry') AND attempt_count < max_attempts;
