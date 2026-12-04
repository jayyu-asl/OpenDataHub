CREATE TABLE IF NOT EXISTS host_intended_role (
    host_id  varchar(64)  NOT NULL,
    role     varchar(255) NOT NULL,
    instance varchar(255) NOT NULL DEFAULT '',
    PRIMARY KEY (host_id, role, instance),
    CONSTRAINT host_intended_role_present CHECK (role <> ''),
    CONSTRAINT host_intended_role_host_reference FOREIGN KEY (host_id) REFERENCES host (host_id)
) ENGINE = InnoDB;
