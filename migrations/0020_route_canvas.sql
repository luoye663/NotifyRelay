-- 同一规则或通道在画布上只有一个位置。未连接的通道也可独立存在。
CREATE TABLE route_canvas_nodes (
    rule_id    TEXT UNIQUE REFERENCES routing_rules(id) ON DELETE CASCADE,
    channel_id TEXT UNIQUE REFERENCES channels(id) ON DELETE CASCADE,
    x          REAL NOT NULL,
    y          REAL NOT NULL,
    CHECK ((rule_id IS NULL) <> (channel_id IS NULL))
) STRICT;

-- 摘要桶需要保留原目标，移除连线后不能把历史记录重新展示为停用的连线。
ALTER TABLE routing_rule_targets ADD COLUMN retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0,1));
