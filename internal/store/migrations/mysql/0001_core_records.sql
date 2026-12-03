CREATE TABLE IF NOT EXISTS operation (
    operation_id     varchar(64)  NOT NULL PRIMARY KEY,
    idempotency_key  varchar(255) NOT NULL,
    kind             varchar(64)  NOT NULL,
    scope            varchar(255) NOT NULL,
    plan_digest      varchar(64)  NOT NULL,
    plan_snapshot    longtext     NOT NULL,
    state            varchar(32)  NOT NULL CHECK (state IN ('approved', 'running', 'cancelling', 'completed', 'failed', 'unresolved', 'cancelled')),
    requested_by     varchar(255) NOT NULL,
    approved_by      varchar(255) NULL,
    approved_at      datetime(6)  NULL,
    controller_epoch bigint       NOT NULL,
    created_at       datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    terminal_at      datetime(6)  NULL,
    UNIQUE KEY operation_idempotency_key (idempotency_key)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS operation_step (
    step_id      varchar(64)  NOT NULL PRIMARY KEY,
    operation_id varchar(64)  NOT NULL,
    ordinal      int          NOT NULL,
    name         varchar(255) NOT NULL,
    state        varchar(32)  NOT NULL,
    depends_on   json         NOT NULL,
    UNIQUE KEY operation_step_ordinal (operation_id, ordinal),
    CONSTRAINT operation_step_operation FOREIGN KEY (operation_id) REFERENCES operation (operation_id)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS target_intent (
    intent_id               varchar(64)  NOT NULL PRIMARY KEY,
    step_id                 varchar(64)  NOT NULL,
    target_ref              varchar(255) NOT NULL,
    desired_state           varchar(255) NOT NULL,
    success_probe           varchar(128) NOT NULL,
    effect_class            varchar(32)  NOT NULL CHECK (effect_class IN ('safely_retransmittable', 'observe_first', 'non_retryable')),
    state                   varchar(32)  NOT NULL CHECK (state IN ('not_run', 'claimed', 'executing', 'completed', 'failed', 'unresolved', 'cancelling', 'cancelled')),
    fence                   bigint       NOT NULL DEFAULT 0,
    holder                  varchar(255) NULL,
    heartbeat_at            datetime(6)  NULL,
    lease_expires_at        datetime(6)  NULL,
    cancel_requested_at     datetime(6)  NULL,
    attempt_count           int          NOT NULL DEFAULT 0,
    terminal_observation_id varchar(64)  NULL,
    UNIQUE KEY target_intent_target (step_id, target_ref),
    KEY target_intent_claimable (state, lease_expires_at),
    CONSTRAINT target_intent_step FOREIGN KEY (step_id) REFERENCES operation_step (step_id)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS attempt (
    attempt_id     varchar(64) NOT NULL PRIMARY KEY,
    intent_id      varchar(64) NOT NULL,
    fence          bigint      NOT NULL,
    state          varchar(32) NOT NULL CHECK (state IN ('issued', 'acked', 'result_received', 'abandoned', 'superseded')),
    command_digest varchar(64) NOT NULL,
    issued_at      datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    acked_at       datetime(6) NULL,
    result_at      datetime(6) NULL,
    UNIQUE KEY attempt_fence (intent_id, fence),
    CONSTRAINT attempt_intent FOREIGN KEY (intent_id) REFERENCES target_intent (intent_id)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS observation (
    observation_id    varchar(64)  NOT NULL PRIMARY KEY,
    intent_id         varchar(64)  NOT NULL,
    attempt_id        varchar(64)  NULL,
    source            varchar(32)  NOT NULL,
    probe             varchar(128) NOT NULL,
    observed_state    varchar(255) NOT NULL,
    satisfies_success tinyint(1)   NOT NULL,
    evidence_digest   varchar(64)  NULL,
    observed_at       datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    terminal          tinyint(1)   NOT NULL DEFAULT 0,
    KEY observation_intent (intent_id, observed_at),
    KEY observation_attempt (attempt_id),
    CONSTRAINT observation_intent_reference FOREIGN KEY (intent_id) REFERENCES target_intent (intent_id),
    CONSTRAINT observation_attempt_reference FOREIGN KEY (attempt_id) REFERENCES attempt (attempt_id)
) ENGINE = InnoDB;
