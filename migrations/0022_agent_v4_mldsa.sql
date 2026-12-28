-- V4 重新配对，旧签名种子不能作为 ML-DSA 密钥复用。独立节点暂时退出目录，
-- 重新注册时从原 push.key 恢复手机端指纹。内嵌节点和已配对设备不受影响。
DELETE FROM agent_identity;
UPDATE agents SET join_hash=NULL, join_until=NULL, token_hash=NULL, spki=NULL
WHERE node_type='standalone';
DROP INDEX idx_agent_auth_key;
ALTER TABLE agents DROP COLUMN auth_public_key;
ALTER TABLE agents ADD COLUMN auth_public_key BLOB CHECK(length(auth_public_key)=1952);
CREATE UNIQUE INDEX idx_agent_auth_key ON agents(auth_public_key) WHERE auth_public_key IS NOT NULL;
