ALTER TABLE messages ADD COLUMN token_name_snapshot TEXT NOT NULL DEFAULT '';
ALTER TABLE messages ADD COLUMN caller_ip TEXT NOT NULL DEFAULT '';

-- 旧消息只能从仍有关联的令牌补齐当前名称，历史调用者 IP 留空。
UPDATE messages
SET token_name_snapshot = api_tokens.name
FROM api_tokens
WHERE messages.api_token_id = api_tokens.id;
