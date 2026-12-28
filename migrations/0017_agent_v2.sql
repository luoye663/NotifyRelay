-- V1 令牌和待用接入码均不能充当 V2 身份。保留节点、分组和手机绑定。
ALTER TABLE agents ADD COLUMN auth_public_key BLOB CHECK(length(auth_public_key)=32);
CREATE UNIQUE INDEX idx_agent_auth_key ON agents(auth_public_key) WHERE auth_public_key IS NOT NULL;
UPDATE agents SET token_hash=NULL,join_hash=NULL,join_until=NULL,spki=NULL;
CREATE TABLE agent_identity (
    id INTEGER PRIMARY KEY CHECK(id=1),
    cipher_version INTEGER NOT NULL,
    nonce BLOB NOT NULL,
    ciphertext BLOB NOT NULL
) STRICT;
-- 旧版本忽略手机端设置，升级后两条链路都应默认开启。
UPDATE app_settings SET value_json=json_set(value_json,'$.push_wss_inner_tls',json('true'),'$.agent_wss_inner_tls',json('true')) WHERE key='system';
