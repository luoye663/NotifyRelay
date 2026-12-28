-- 规则位置仍按规则唯一。每个通道实例独立定位，多个实例可引用同一个真实通道。
-- 丢弃单节点版画布的坐标，首次打开时根据现有路由重新布局。
DROP TABLE route_canvas_nodes;
CREATE TABLE route_canvas_nodes (
    rule_id    TEXT UNIQUE REFERENCES routing_rules(id) ON DELETE CASCADE,
    node_id    TEXT UNIQUE,
    channel_id TEXT REFERENCES channels(id) ON DELETE CASCADE,
    x          REAL NOT NULL,
    y          REAL NOT NULL,
    CHECK ((rule_id IS NULL) = (node_id IS NOT NULL)),
    CHECK ((node_id IS NULL) = (channel_id IS NULL))
) STRICT;
CREATE INDEX idx_canvas_channel ON route_canvas_nodes(channel_id);

CREATE TABLE route_canvas_target_nodes (
    target_id TEXT PRIMARY KEY REFERENCES routing_rule_targets(id) ON DELETE CASCADE,
    node_id   TEXT NOT NULL REFERENCES route_canvas_nodes(node_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX idx_canvas_target_node ON route_canvas_target_nodes(node_id);
