CREATE TABLE IF NOT EXISTS operation (
    operation_id     varchar(64)  NOT NULL PRIMARY KEY,
    idempotency_key  varchar(255) NOT NULL,
    kind             varchar(64)  NOT NULL,
    scope            varchar(255) NOT NULL,
    plan_digest      varchar(64)  NOT NULL,
    plan_snapshot    text         NOT NULL,
    state            varchar(32)  NOT NULL CHECK (state IN ('approved', 'running', 'cancelling', 'completed', 'failed', 'unresolved', 'cancelled')),
    requested_by     varchar(255) NOT NULL,
    approved_by      varchar(255),
    approved_at      timestamptz,
    controller_epoch bigint       NOT NULL,
    created_at       timestamptz  NOT NULL DEFAULT now(),
    terminal_at      timestamptz,
    CONSTRAINT operation_idempotency_key UNIQUE (idempotency_key)
);

CREATE TABLE IF NOT EXISTS operation_step (
    step_id      varchar(64)  NOT NULL PRIMARY KEY,
    operation_id varchar(64)  NOT NULL,
    ordinal      integer      NOT NULL,
    name         varchar(255) NOT NULL,
    state        varchar(32)  NOT NULL,
    depends_on   text         NOT NULL CHECK (depends_on::json IS NOT NULL),
    CONSTRAINT operation_step_ordinal UNIQUE (operation_id, ordinal),
    CONSTRAINT operation_step_operation FOREIGN KEY (operation_id) REFERENCES operation (operation_id)
);

CREATE TABLE IF NOT EXISTS target_intent (
    intent_id               varchar(64)  NOT NULL PRIMARY KEY,
    step_id                 varchar(64)  NOT NULL,
    target_ref              varchar(255) NOT NULL,
    desired_state           varchar(255) NOT NULL,
    success_probe           varchar(128) NOT NULL,
    effect_class            varchar(32)  NOT NULL CHECK (effect_class IN ('safely_retransmittable', 'observe_first', 'non_retryable')),
    state                   varchar(32)  NOT NULL CHECK (state IN ('not_run', 'claimed', 'executing', 'completed', 'failed', 'unresolved', 'cancelling', 'cancelled')),
    fence                   bigint       NOT NULL DEFAULT 0,
    holder                  varchar(255),
    heartbeat_at            timestamptz,
    lease_expires_at        timestamptz,
    cancel_requested_at     timestamptz,
    attempt_count           integer      NOT NULL DEFAULT 0,
    terminal_observation_id varchar(64),
    CONSTRAINT target_intent_target UNIQUE (step_id, target_ref),
    CONSTRAINT target_intent_step FOREIGN KEY (step_id) REFERENCES operation_step (step_id)
);

CREATE INDEX IF NOT EXISTS target_intent_claimable ON target_intent (state, lease_expires_at);

CREATE TABLE IF NOT EXISTS attempt (
    attempt_id     varchar(64) NOT NULL PRIMARY KEY,
    intent_id      varchar(64) NOT NULL,
    fence          bigint      NOT NULL,
    state          varchar(32) NOT NULL CHECK (state IN ('issued', 'acked', 'result_received', 'abandoned', 'superseded')),
    command_digest varchar(64) NOT NULL,
    issued_at      timestamptz NOT NULL DEFAULT now(),
    acked_at       timestamptz,
    result_at      timestamptz,
    CONSTRAINT attempt_fence UNIQUE (intent_id, fence),
    CONSTRAINT attempt_intent FOREIGN KEY (intent_id) REFERENCES target_intent (intent_id)
);

CREATE TABLE IF NOT EXISTS observation (
    observation_id    varchar(64)  NOT NULL PRIMARY KEY,
    intent_id         varchar(64)  NOT NULL,
    attempt_id        varchar(64),
    source            varchar(32)  NOT NULL,
    probe             varchar(128) NOT NULL,
    observed_state    varchar(255) NOT NULL,
    satisfies_success boolean      NOT NULL,
    evidence_digest   varchar(64),
    observed_at       timestamptz  NOT NULL DEFAULT now(),
    terminal          boolean      NOT NULL DEFAULT false,
    CONSTRAINT observation_intent_reference FOREIGN KEY (intent_id) REFERENCES target_intent (intent_id),
    CONSTRAINT observation_attempt_reference FOREIGN KEY (attempt_id) REFERENCES attempt (attempt_id)
);

CREATE INDEX IF NOT EXISTS observation_intent ON observation (intent_id, observed_at);

CREATE INDEX IF NOT EXISTS observation_attempt ON observation (attempt_id);
