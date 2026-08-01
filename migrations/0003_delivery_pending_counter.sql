CREATE TABLE delivery_queue_counters (
    id                  INTEGER PRIMARY KEY CHECK (id = 1),
    pending_retry_count INTEGER NOT NULL CHECK (pending_retry_count >= 0)
) STRICT;

INSERT INTO delivery_queue_counters(id, pending_retry_count)
SELECT 1, count(*) FROM deliveries WHERE status IN ('pending', 'retry');

CREATE INDEX idx_messages_expires
    ON messages(expires_at_ms) WHERE expires_at_ms IS NOT NULL;

CREATE INDEX idx_deliveries_test_due
    ON deliveries(channel_id, status, available_at_ms, priority DESC, created_at_ms)
    WHERE kind = 'test';

CREATE TRIGGER deliveries_pending_counter_insert
AFTER INSERT ON deliveries
WHEN new.status IN ('pending', 'retry')
BEGIN
    UPDATE delivery_queue_counters
    SET pending_retry_count = pending_retry_count + 1
    WHERE id = 1;
END;

CREATE TRIGGER deliveries_pending_counter_update
AFTER UPDATE OF status ON deliveries
WHEN (old.status IN ('pending', 'retry')) <> (new.status IN ('pending', 'retry'))
BEGIN
    UPDATE delivery_queue_counters
    SET pending_retry_count = pending_retry_count
        + CASE WHEN new.status IN ('pending', 'retry') THEN 1 ELSE -1 END
    WHERE id = 1;
END;

CREATE TRIGGER deliveries_pending_counter_delete
AFTER DELETE ON deliveries
WHEN old.status IN ('pending', 'retry')
BEGIN
    UPDATE delivery_queue_counters
    SET pending_retry_count = pending_retry_count - 1
    WHERE id = 1;
END;
