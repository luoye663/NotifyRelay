-- 只在会话建立及结束时更新，不持久化每次心跳。
ALTER TABLE push_devices ADD COLUMN last_connected_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE push_devices ADD COLUMN last_activity_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE push_devices ADD COLUMN last_offline_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE push_devices ADD COLUMN last_transport TEXT NOT NULL DEFAULT '';
ALTER TABLE push_devices ADD COLUMN last_network TEXT NOT NULL DEFAULT '';
