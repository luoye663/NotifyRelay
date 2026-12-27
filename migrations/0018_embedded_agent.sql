-- 内嵌节点由管理员首次保存时创建。独立节点沿用已有身份和推送公钥。
ALTER TABLE agents ADD COLUMN node_type TEXT NOT NULL DEFAULT 'standalone'
    CHECK (node_type='standalone' OR (node_type='embedded' AND id='EMBEDDED000000000000000000'));
ALTER TABLE agents ADD COLUMN embedded_enabled INTEGER NOT NULL DEFAULT 0
    CHECK (embedded_enabled IN (0,1) AND (embedded_enabled=0 OR node_type='embedded'));
