CREATE TABLE IF NOT EXISTS host_role_data_path (
    host_id      varchar(64)  NOT NULL,
    role         varchar(255) NOT NULL,
    instance     varchar(255) NOT NULL DEFAULT '',
    path         varchar(512) NOT NULL,
    mount_point  varchar(512) NOT NULL,
    system_disk  int          NOT NULL DEFAULT 0,
    risk         varchar(512) NOT NULL DEFAULT '',
    confirmed_by varchar(255) NOT NULL,
    confirmed_at datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (host_id, role, instance),
    CONSTRAINT host_role_data_path_present CHECK (path <> '' AND mount_point <> ''),
    CONSTRAINT host_role_data_path_host_reference FOREIGN KEY (host_id) REFERENCES host (host_id)
) ENGINE = InnoDB;
