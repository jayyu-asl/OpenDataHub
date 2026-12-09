CREATE TABLE IF NOT EXISTS role_instance_state (
    cluster_name      varchar(128) NOT NULL,
    host              varchar(128) NOT NULL,
    service           varchar(128) NOT NULL,
    definition_major  int          NOT NULL,
    role              varchar(128) NOT NULL,
    instance          varchar(128) NOT NULL,
    state             varchar(64)  NOT NULL,
    observed_state    varchar(64)  NOT NULL,
    evidence_digest   varchar(64)  NOT NULL,
    operation_id      varchar(64),
    updated_at        datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (cluster_name, host, service, definition_major, role, instance),
    CONSTRAINT role_instance_state_present CHECK (state <> ''),
    CONSTRAINT role_instance_state_operation_reference FOREIGN KEY (operation_id) REFERENCES operation (operation_id)
) ENGINE = InnoDB;
