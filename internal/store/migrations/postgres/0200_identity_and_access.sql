CREATE TABLE IF NOT EXISTS identity (
    identity_id   varchar(64)  NOT NULL PRIMARY KEY,
    username      varchar(255) NOT NULL,
    password_hash varchar(255) NOT NULL,
    display_name  varchar(255) NOT NULL,
    created_at    timestamptz  NOT NULL DEFAULT now(),
    disabled_at   timestamptz,
    CONSTRAINT identity_username UNIQUE (username),
    CONSTRAINT identity_username_present CHECK (username <> ''),
    CONSTRAINT identity_display_name_present CHECK (display_name <> ''),
    CONSTRAINT identity_password_hash_encoded CHECK (password_hash LIKE '$argon2id$%')
);

CREATE TABLE IF NOT EXISTS identity_grant (
    grant_id    bigint       GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    identity_id varchar(64)  NOT NULL,
    scope       varchar(255) NOT NULL,
    verb        varchar(32)  NOT NULL,
    object      varchar(255) NOT NULL,
    created_at  timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT identity_grant_unique UNIQUE (identity_id, scope, verb, object),
    CONSTRAINT identity_grant_scope_present CHECK (scope <> ''),
    CONSTRAINT identity_grant_verb_present CHECK (verb <> ''),
    CONSTRAINT identity_grant_object_present CHECK (object <> ''),
    CONSTRAINT identity_grant_identity FOREIGN KEY (identity_id) REFERENCES identity (identity_id)
);

CREATE TABLE IF NOT EXISTS session (
    session_id          varchar(64) NOT NULL PRIMARY KEY,
    identity_id         varchar(64) NOT NULL,
    csrf_hash           varchar(64) NOT NULL,
    created_at          timestamptz NOT NULL DEFAULT now(),
    last_seen_at        timestamptz NOT NULL DEFAULT now(),
    idle_expires_at     timestamptz NOT NULL,
    absolute_expires_at timestamptz NOT NULL,
    revoked_at          timestamptz,
    CONSTRAINT session_csrf_hash_present CHECK (csrf_hash <> ''),
    CONSTRAINT session_lifetimes CHECK (idle_expires_at <= absolute_expires_at),
    CONSTRAINT session_identity FOREIGN KEY (identity_id) REFERENCES identity (identity_id)
);

CREATE INDEX IF NOT EXISTS session_identity ON session (identity_id);

CREATE TABLE IF NOT EXISTS bearer_token (
    token_id     varchar(64)  NOT NULL PRIMARY KEY,
    identity_id  varchar(64)  NOT NULL,
    name         varchar(255) NOT NULL,
    token_hash   varchar(64)  NOT NULL,
    created_at   timestamptz  NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    revoked_at   timestamptz,
    CONSTRAINT bearer_token_hash UNIQUE (token_hash),
    CONSTRAINT bearer_token_name_present CHECK (name <> ''),
    CONSTRAINT bearer_token_hash_present CHECK (token_hash <> ''),
    CONSTRAINT bearer_token_identity FOREIGN KEY (identity_id) REFERENCES identity (identity_id)
);

CREATE INDEX IF NOT EXISTS bearer_token_identity ON bearer_token (identity_id);

CREATE TABLE IF NOT EXISTS bootstrap_token (
    bootstrap_token_id varchar(64) NOT NULL PRIMARY KEY,
    token_hash         varchar(64) NOT NULL,
    created_at         timestamptz NOT NULL DEFAULT now(),
    expires_at         timestamptz NOT NULL,
    used_at            timestamptz,
    CONSTRAINT bootstrap_token_hash UNIQUE (token_hash),
    CONSTRAINT bootstrap_token_expiry CHECK (expires_at > created_at)
);
