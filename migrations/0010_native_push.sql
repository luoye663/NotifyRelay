CREATE TABLE push_devices (
    id TEXT PRIMARY KEY,
    channel_id TEXT NOT NULL UNIQUE REFERENCES channels(id) ON DELETE CASCADE,
    cipher_version INTEGER NOT NULL, nonce BLOB NOT NULL, ciphertext BLOB NOT NULL,
    pair_until_ms INTEGER,
    name TEXT NOT NULL DEFAULT '', os TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '',
    paired_at_ms INTEGER,
    CHECK ((pair_until_ms IS NULL) <> (paired_at_ms IS NULL))
) STRICT;

-- 入队时冻结接收方。定时任务、过期租约和死信重放均不能越过解绑边界。
CREATE TABLE push_targets (
    delivery_id TEXT PRIMARY KEY REFERENCES deliveries(id) ON DELETE CASCADE,
    device_id TEXT NOT NULL
) STRICT;
CREATE TRIGGER push_capture AFTER INSERT ON deliveries
WHEN NEW.provider_type_snapshot='notifyrelay'
BEGIN
    INSERT INTO push_targets(delivery_id,device_id) VALUES(NEW.id,
        CASE WHEN NEW.replay_of_delivery_id IS NOT NULL
        THEN (SELECT device_id FROM push_targets WHERE delivery_id=NEW.replay_of_delivery_id)
        ELSE (SELECT id FROM push_devices WHERE channel_id=NEW.channel_id AND paired_at_ms IS NOT NULL) END);
END;

CREATE TABLE push_inbox (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    delivery_id TEXT NOT NULL UNIQUE REFERENCES push_targets(delivery_id) ON DELETE CASCADE,
    device_id TEXT NOT NULL,
    enqueued_ms INTEGER NOT NULL, expires_ms INTEGER NOT NULL,
    ack_ms INTEGER, read_ms INTEGER, cancelled INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX push_pending ON push_inbox(device_id,seq) WHERE ack_ms IS NULL AND cancelled=0;
CREATE INDEX push_expiry ON push_inbox(expires_ms);

-- 投递状态和收件箱共用租约校验后的提交事务，按提交顺序分配序号。
CREATE TRIGGER push_enqueue AFTER UPDATE OF status ON deliveries
WHEN NEW.provider_type_snapshot='notifyrelay' AND NEW.status='succeeded' AND OLD.status='processing'
BEGIN
    INSERT INTO push_inbox(delivery_id,device_id,enqueued_ms,expires_ms,cancelled)
    SELECT NEW.id,t.device_id,NEW.completed_at_ms,
        min(NEW.completed_at_ms+604800000,coalesce(m.expires_at_ms,9223372036854775807)),
        NOT EXISTS (SELECT 1 FROM push_devices WHERE id=t.device_id)
    FROM push_targets t JOIN messages m ON m.id=NEW.message_id WHERE t.delivery_id=NEW.id;
    SELECT CASE WHEN changes()<>1 THEN RAISE(ABORT,'missing push target') END;
END;

-- 撤销绑定也取消尚未生成投递任务的摘要，避免旧消息随新绑定发送。
CREATE TRIGGER push_unbind AFTER DELETE ON push_devices
WHEN OLD.paired_at_ms IS NOT NULL
BEGIN
    UPDATE push_inbox SET cancelled=1 WHERE device_id=OLD.id AND ack_ms IS NULL AND cancelled=0;
    UPDATE digest_buckets SET status='cancelled',lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL
        WHERE channel_id=OLD.channel_id AND status IN ('open','processing','error');
END;
CREATE TRIGGER push_archive AFTER UPDATE OF archived_at_ms ON channels
WHEN NEW.provider_type='notifyrelay' AND NEW.archived_at_ms IS NOT NULL
BEGIN
    DELETE FROM push_devices WHERE channel_id=NEW.id;
END;
