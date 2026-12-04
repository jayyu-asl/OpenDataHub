CREATE TABLE IF NOT EXISTS bundle_activation (
    activation_id     varchar(64)  NOT NULL PRIMARY KEY,
    host_id           varchar(64)  NOT NULL,
    bundle_id         varchar(255) NOT NULL,
    identity          varchar(128) NOT NULL,
    selected          tinyint(1)   NOT NULL DEFAULT 0,
    recovery_required tinyint(1)   NOT NULL DEFAULT 0,
    created_at        datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at        datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    UNIQUE KEY bundle_activation_once (host_id, bundle_id),
    CONSTRAINT bundle_activation_host_reference FOREIGN KEY (host_id) REFERENCES host (host_id)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS bundle_activation_state (
    state_id      varchar(64)  NOT NULL PRIMARY KEY,
    activation_id varchar(64)  NOT NULL,
    state         varchar(32)  NOT NULL,
    reached_at    datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    reached_by    varchar(255) NOT NULL,
    evidence      text         NOT NULL,
    UNIQUE KEY bundle_activation_state_once (activation_id, state),
    CONSTRAINT bundle_activation_state_admitted CHECK (state IN ('downloaded', 'verified', 'distributed_staged', 'selected_active', 'actually_running', 'validated')),
    CONSTRAINT bundle_activation_state_activation_reference FOREIGN KEY (activation_id) REFERENCES bundle_activation (activation_id),
    KEY bundle_activation_state_activation (activation_id, state)
) ENGINE = InnoDB;
