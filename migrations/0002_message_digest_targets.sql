CREATE TABLE message_digest_targets (
    message_id       TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    bucket_id        TEXT NOT NULL REFERENCES digest_buckets(id) ON DELETE CASCADE,
    route_target_id  TEXT NOT NULL REFERENCES routing_rule_targets(id),
    created_at_ms    INTEGER NOT NULL,
    PRIMARY KEY(message_id, route_target_id)
) STRICT;
CREATE INDEX idx_message_digest_targets_bucket ON message_digest_targets(bucket_id);
