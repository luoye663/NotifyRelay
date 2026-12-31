-- 调度只读取活跃投递，完成后无需再维护通道下的状态和到期时间。
DROP INDEX idx_deliveries_channel_due;
CREATE INDEX idx_deliveries_channel_due ON deliveries(channel_id,status,available_at_ms)
    WHERE status IN ('pending','retry','processing');

-- 发送尝试按投递或节点查询，历史清理随投递级联删除。
DROP INDEX idx_attempts_created;

-- 只有在途任务需要按租约时间恢复。全量状态索引改按创建时间排列，
-- 供状态筛选、积压分页和概览分组共用。
DROP INDEX idx_deliveries_lease;
CREATE INDEX idx_deliveries_lease ON deliveries(lease_until_ms) WHERE status='processing';
CREATE INDEX idx_deliveries_status_created ON deliveries(status,created_at_ms);

-- 历史分页沿创建时间和投递 ID 逆序读取，同时覆盖对通道外键的反查。
CREATE INDEX idx_deliveries_channel_created ON deliveries(channel_id,created_at_ms,id);
