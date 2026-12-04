CREATE TABLE IF NOT EXISTS cluster (
    name       varchar(255) NOT NULL PRIMARY KEY,
    created_at timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT cluster_name_present CHECK (name <> '')
);

CREATE TABLE IF NOT EXISTS host (
    host_id                  varchar(64)  NOT NULL PRIMARY KEY,
    cluster_name             varchar(255) NOT NULL,
    dns_name                 varchar(255) NOT NULL,
    ssh_host_key_fingerprint varchar(255) NOT NULL,
    state                    varchar(32)  NOT NULL CHECK (state IN ('inventory', 'enrolled')),
    agent_id                 varchar(64),
    agent_version            varchar(64),
    last_seen_at             timestamptz,
    enrolled_at              timestamptz,
    created_at               timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT host_cluster_dns UNIQUE (cluster_name, dns_name),
    CONSTRAINT host_dns_name_present CHECK (dns_name <> ''),
    CONSTRAINT host_ssh_fingerprint_present CHECK (ssh_host_key_fingerprint <> ''),
    CONSTRAINT host_cluster FOREIGN KEY (cluster_name) REFERENCES cluster (name)
);

CREATE INDEX IF NOT EXISTS host_cluster ON host (cluster_name);

CREATE INDEX IF NOT EXISTS host_agent ON host (agent_id);

CREATE TABLE IF NOT EXISTS enrollment_token (
    token_id   varchar(64) NOT NULL PRIMARY KEY,
    token_hash varchar(64) NOT NULL,
    host_id    varchar(64) NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    CONSTRAINT enrollment_token_hash UNIQUE (token_hash),
    CONSTRAINT enrollment_token_lifetime CHECK (expires_at > created_at),
    CONSTRAINT enrollment_token_host FOREIGN KEY (host_id) REFERENCES host (host_id)
);

CREATE INDEX IF NOT EXISTS enrollment_token_host ON enrollment_token (host_id);

CREATE TABLE IF NOT EXISTS agent_certificate (
    serial     varchar(64) NOT NULL PRIMARY KEY,
    host_id    varchar(64) NOT NULL,
    agent_id   varchar(64) NOT NULL,
    role       varchar(32) NOT NULL CHECK (role = 'client'),
    not_before timestamptz NOT NULL,
    not_after  timestamptz NOT NULL,
    issued_at  timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz,
    CONSTRAINT agent_certificate_agent_present CHECK (agent_id <> ''),
    CONSTRAINT agent_certificate_lifetime CHECK (not_after > not_before),
    CONSTRAINT agent_certificate_host FOREIGN KEY (host_id) REFERENCES host (host_id)
);

CREATE INDEX IF NOT EXISTS agent_certificate_host ON agent_certificate (host_id);

CREATE INDEX IF NOT EXISTS agent_certificate_agent ON agent_certificate (agent_id);
