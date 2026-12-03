CREATE TABLE IF NOT EXISTS cluster (
    name       varchar(255) NOT NULL PRIMARY KEY,
    created_at datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    CONSTRAINT cluster_name_present CHECK (name <> '')
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS host (
    host_id                  varchar(64)  NOT NULL PRIMARY KEY,
    cluster_name             varchar(255) NOT NULL,
    dns_name                 varchar(255) NOT NULL,
    ssh_host_key_fingerprint varchar(255) NOT NULL,
    state                    varchar(32)  NOT NULL CHECK (state IN ('inventory', 'enrolled')),
    agent_id                 varchar(64)  NULL,
    agent_version            varchar(64)  NULL,
    last_seen_at             datetime(6)  NULL,
    enrolled_at              datetime(6)  NULL,
    created_at               datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    UNIQUE KEY host_cluster_dns (cluster_name, dns_name),
    KEY host_cluster (cluster_name),
    KEY host_agent (agent_id),
    CONSTRAINT host_dns_name_present CHECK (dns_name <> ''),
    CONSTRAINT host_ssh_fingerprint_present CHECK (ssh_host_key_fingerprint <> ''),
    CONSTRAINT host_cluster_reference FOREIGN KEY (cluster_name) REFERENCES cluster (name)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS enrollment_token (
    token_id   varchar(64) NOT NULL PRIMARY KEY,
    token_hash varchar(64) NOT NULL,
    host_id    varchar(64) NOT NULL,
    created_at datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    expires_at datetime(6) NOT NULL,
    used_at    datetime(6) NULL,
    UNIQUE KEY enrollment_token_hash (token_hash),
    KEY enrollment_token_host (host_id),
    CONSTRAINT enrollment_token_lifetime CHECK (expires_at > created_at),
    CONSTRAINT enrollment_token_host_reference FOREIGN KEY (host_id) REFERENCES host (host_id)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS agent_certificate (
    serial     varchar(64) NOT NULL PRIMARY KEY,
    host_id    varchar(64) NOT NULL,
    agent_id   varchar(64) NOT NULL,
    role       varchar(32) NOT NULL CHECK (role = 'client'),
    not_before datetime(6) NOT NULL,
    not_after  datetime(6) NOT NULL,
    issued_at  datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    revoked_at datetime(6) NULL,
    KEY agent_certificate_host (host_id),
    KEY agent_certificate_agent (agent_id),
    CONSTRAINT agent_certificate_agent_present CHECK (agent_id <> ''),
    CONSTRAINT agent_certificate_lifetime CHECK (not_after > not_before),
    CONSTRAINT agent_certificate_host_reference FOREIGN KEY (host_id) REFERENCES host (host_id)
) ENGINE = InnoDB;
