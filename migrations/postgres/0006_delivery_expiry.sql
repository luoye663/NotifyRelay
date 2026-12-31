-- 新的即时投递保存消息有效期，领取时先跳过已过期的积压。旧记录保留 NULL，仍查消息表。
ALTER TABLE deliveries ADD COLUMN message_expires_at_ms BIGINT;

-- 保持原领取顺序，扫描索引时直接排除过期投递，减少回表和按消息 ID 查询的次数。
-- NULL 代表没有副本或没有到期时间，在索引中按最大值处理，领取前仍检查消息。
DROP INDEX idx_deliveries_claim;
CREATE INDEX idx_deliveries_claim
    ON deliveries(channel_id,priority DESC,available_at_ms,created_at_ms,coalesce(message_expires_at_ms,9223372036854775807))
    WHERE status IN ('pending','retry') AND attempt_count < max_attempts;

-- 延长或清除有效期时不能让旧值挡住领取。在途任务也可能重试。
CREATE FUNCTION sync_delivery_expiry() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE deliveries SET message_expires_at_ms=NEW.expires_at_ms
    WHERE message_id=NEW.id AND status IN ('pending','retry','processing');
    RETURN NULL;
END;
$$;
CREATE TRIGGER sync_delivery_expiry AFTER UPDATE OF expires_at_ms ON messages
FOR EACH ROW WHEN (OLD.expires_at_ms IS DISTINCT FROM NEW.expires_at_ms)
EXECUTE FUNCTION sync_delivery_expiry();
