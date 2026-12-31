-- 新的即时投递保存消息有效期，领取时先跳过已过期的积压。旧记录保留 NULL，仍查消息表。
ALTER TABLE deliveries ADD COLUMN message_expires_at_ms INTEGER;

-- 延长或清除有效期时不能让旧值挡住领取。在途任务也可能重试。
CREATE TRIGGER sync_delivery_expiry AFTER UPDATE OF expires_at_ms ON messages
WHEN OLD.expires_at_ms IS NOT NEW.expires_at_ms
BEGIN
    UPDATE deliveries SET message_expires_at_ms=NEW.expires_at_ms
    WHERE message_id=NEW.id AND status IN ('pending','retry','processing');
END;
