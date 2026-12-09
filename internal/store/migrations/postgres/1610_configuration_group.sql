CREATE TABLE IF NOT EXISTS configuration_group (
    cluster_name     varchar(255) NOT NULL,
    definition_id    varchar(255) NOT NULL,
    definition_major integer      NOT NULL,
    role             varchar(255) NOT NULL,
    version          integer      NOT NULL,
    baseline         text         NOT NULL,
    override_entries text         NOT NULL,
    actor            varchar(255) NOT NULL,
    updated_at       timestamptz  NOT NULL DEFAULT now(),
    PRIMARY KEY (cluster_name, definition_id, definition_major, role),
    CONSTRAINT configuration_group_version CHECK (version > 0)
);

CREATE TABLE IF NOT EXISTS configuration_change (
    change_id        varchar(64)  NOT NULL,
    cluster_name     varchar(255) NOT NULL,
    definition_id    varchar(255) NOT NULL,
    definition_major integer      NOT NULL,
    role             varchar(255) NOT NULL,
    version          integer      NOT NULL,
    rendered         text         NOT NULL,
    diff             text         NOT NULL,
    actor            varchar(255) NOT NULL,
    effective        varchar(255) NOT NULL,
    operation_id     varchar(64),
    created_at       timestamptz  NOT NULL DEFAULT now(),
    PRIMARY KEY (change_id),
    CONSTRAINT configuration_change_version_once UNIQUE (cluster_name, definition_id, definition_major, role, version),
    CONSTRAINT configuration_change_operation FOREIGN KEY (operation_id) REFERENCES operation (operation_id)
);

CREATE TABLE IF NOT EXISTS configuration_change_file (
    change_id  varchar(64)  NOT NULL,
    instance   varchar(255) NOT NULL,
    host       varchar(255) NOT NULL,
    path       varchar(255) NOT NULL,
    file_mode  varchar(16)  NOT NULL,
    file_owner varchar(255) NOT NULL,
    file_group varchar(255) NOT NULL,
    digest     varchar(64)  NOT NULL,
    content    text         NOT NULL,
    PRIMARY KEY (change_id, instance, path),
    CONSTRAINT configuration_change_file_change FOREIGN KEY (change_id) REFERENCES configuration_change (change_id)
);
