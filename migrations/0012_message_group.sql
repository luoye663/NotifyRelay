-- 客户端展示分组独立于路由规则和服务端摘要桶。
ALTER TABLE messages ADD COLUMN group_key TEXT NOT NULL DEFAULT '';
