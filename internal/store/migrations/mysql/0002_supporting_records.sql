CREATE TABLE IF NOT EXISTS controller_epoch (
    epoch_id     smallint     NOT NULL PRIMARY KEY CHECK (epoch_id = 1),
    epoch_value  bigint       NOT NULL,
    holder       varchar(255) NOT NULL,
    heartbeat_at datetime(6)  NOT NULL,
    expires_at   datetime(6)  NOT NULL
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS management_audit (
    audit_id         bigint       NOT NULL AUTO_INCREMENT PRIMARY KEY,
    occurred_at      datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    actor            varchar(255) NOT NULL,
    action           varchar(64)  NOT NULL,
    object_type      varchar(64)  NOT NULL,
    object_id        varchar(64)  NOT NULL,
    prev_state       varchar(32)  NULL,
    new_state        varchar(32)  NULL,
    controller_epoch bigint       NOT NULL,
    detail           longtext     NULL,
    prev_hash        varchar(64)  NULL,
    row_hash         varchar(64)  NOT NULL
) ENGINE = InnoDB;
