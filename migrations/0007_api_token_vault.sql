CREATE TABLE admin_token_vaults (
    user_id               TEXT PRIMARY KEY REFERENCES admin_users(id) ON DELETE CASCADE,
    cipher_version        INTEGER NOT NULL,
    public_key            BLOB NOT NULL,
    encrypted_private_key BLOB NOT NULL,
    nonce                 BLOB NOT NULL,
    kdf_salt              BLOB NOT NULL,
    kdf_params            TEXT NOT NULL,
    created_at_ms         INTEGER NOT NULL,
    updated_at_ms         INTEGER NOT NULL
) STRICT;

CREATE TABLE api_token_secrets (
    token_id              TEXT PRIMARY KEY REFERENCES api_tokens(id) ON DELETE CASCADE,
    cipher_version        INTEGER NOT NULL,
    ephemeral_public_key  BLOB NOT NULL,
    nonce                 BLOB NOT NULL,
    ciphertext            BLOB NOT NULL,
    updated_at_ms         INTEGER NOT NULL
) STRICT;
