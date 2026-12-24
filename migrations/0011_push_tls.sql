-- 只有迁移时建立的空行可以初始化身份。行丢失或密文损坏时必须恢复备份。
CREATE TABLE push_tls_identity (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    cipher_version INTEGER, nonce BLOB, ciphertext BLOB,
    CHECK ((cipher_version IS NULL AND nonce IS NULL AND ciphertext IS NULL)
        OR (cipher_version IS NOT NULL AND nonce IS NOT NULL AND ciphertext IS NOT NULL))
) STRICT;
INSERT INTO push_tls_identity(id) VALUES(1);
