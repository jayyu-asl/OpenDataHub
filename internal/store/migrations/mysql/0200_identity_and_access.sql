CREATE TABLE IF NOT EXISTS identity (
    identity_id   varchar(64)  NOT NULL PRIMARY KEY,
    username      varchar(255) NOT NULL,
    password_hash varchar(255) NOT NULL,
    display_name  varchar(255) NOT NULL,
    created_at    datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    disabled_at   datetime(6)  NULL,
    UNIQUE KEY identity_username (username),
    CONSTRAINT identity_username_present CHECK (username <> ''),
    CONSTRAINT identity_display_name_present CHECK (display_name <> ''),
    CONSTRAINT identity_password_hash_encoded CHECK (password_hash LIKE '$argon2id$%')
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS identity_grant (
    grant_id    bigint       NOT NULL AUTO_INCREMENT PRIMARY KEY,
    identity_id varchar(64)  NOT NULL,
    scope       varchar(255) NOT NULL,
    verb        varchar(32)  NOT NULL,
    object      varchar(255) NOT NULL,
    created_at  datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    UNIQUE KEY identity_grant_unique (identity_id, scope, verb, object),
    KEY identity_grant_identity (identity_id),
    CONSTRAINT identity_grant_scope_present CHECK (scope <> ''),
    CONSTRAINT identity_grant_verb_present CHECK (verb <> ''),
    CONSTRAINT identity_grant_object_present CHECK (object <> ''),
    CONSTRAINT identity_grant_owner FOREIGN KEY (identity_id) REFERENCES identity (identity_id)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS session (
    session_id          varchar(64) NOT NULL PRIMARY KEY,
    identity_id         varchar(64) NOT NULL,
    csrf_hash           varchar(64) NOT NULL,
    created_at          datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    last_seen_at        datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    idle_expires_at     datetime(6) NOT NULL,
    absolute_expires_at datetime(6) NOT NULL,
    revoked_at          datetime(6) NULL,
    KEY session_identity (identity_id),
    CONSTRAINT session_csrf_hash_present CHECK (csrf_hash <> ''),
    CONSTRAINT session_lifetimes CHECK (idle_expires_at <= absolute_expires_at),
    CONSTRAINT session_owner FOREIGN KEY (identity_id) REFERENCES identity (identity_id)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS bearer_token (
    token_id     varchar(64)  NOT NULL PRIMARY KEY,
    identity_id  varchar(64)  NOT NULL,
    name         varchar(255) NOT NULL,
    token_hash   varchar(64)  NOT NULL,
    created_at   datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    last_used_at datetime(6)  NULL,
    revoked_at   datetime(6)  NULL,
    UNIQUE KEY bearer_token_hash (token_hash),
    KEY bearer_token_identity (identity_id),
    CONSTRAINT bearer_token_name_present CHECK (name <> ''),
    CONSTRAINT bearer_token_hash_present CHECK (token_hash <> ''),
    CONSTRAINT bearer_token_owner FOREIGN KEY (identity_id) REFERENCES identity (identity_id)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS bootstrap_token (
    bootstrap_token_id varchar(64) NOT NULL PRIMARY KEY,
    token_hash         varchar(64) NOT NULL,
    created_at         datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    expires_at         datetime(6) NOT NULL,
    used_at            datetime(6) NULL,
    UNIQUE KEY bootstrap_token_hash (token_hash),
    CONSTRAINT bootstrap_token_expiry CHECK (expires_at > created_at)
) ENGINE = InnoDB;
