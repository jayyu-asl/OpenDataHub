CREATE TABLE IF NOT EXISTS controller_epoch (
    epoch_id     smallint    NOT NULL PRIMARY KEY CHECK (epoch_id = 1),
    epoch_value  bigint      NOT NULL,
    holder       varchar(255) NOT NULL,
    heartbeat_at timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS management_audit (
    audit_id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at      timestamptz NOT NULL DEFAULT now(),
    actor            varchar(255) NOT NULL,
    action           varchar(64) NOT NULL,
    object_type      varchar(64) NOT NULL,
    object_id        varchar(64) NOT NULL,
    prev_state       varchar(32),
    new_state        varchar(32),
    controller_epoch bigint      NOT NULL,
    detail           text,
    prev_hash        varchar(64),
    row_hash         varchar(64) NOT NULL
);
