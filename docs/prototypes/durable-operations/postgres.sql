CREATE TABLE controller_epoch (
    epoch_id     smallint    PRIMARY KEY CHECK (epoch_id = 1),
    epoch_value  bigint      NOT NULL,
    holder       text        NOT NULL,
    heartbeat_at timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL
);

CREATE TABLE operation (
    operation_id     text        PRIMARY KEY,
    idempotency_key  text        NOT NULL UNIQUE,
    kind             text        NOT NULL,
    scope            text        NOT NULL,
    plan_digest      text        NOT NULL,
    plan_snapshot    text        NOT NULL,
    state            text        NOT NULL,
    requested_by     text        NOT NULL,
    approved_by      text,
    approved_at      timestamptz,
    controller_epoch bigint      NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    terminal_at      timestamptz
);

CREATE TABLE operation_step (
    step_id      text    PRIMARY KEY,
    operation_id text    NOT NULL REFERENCES operation (operation_id),
    ordinal      integer NOT NULL,
    name         text    NOT NULL,
    state        text    NOT NULL,
    depends_on   text    NOT NULL DEFAULT '[]'
);

CREATE UNIQUE INDEX operation_step_ordinal ON operation_step (operation_id, ordinal);

CREATE TABLE target_intent (
    intent_id               text        PRIMARY KEY,
    step_id                 text        NOT NULL REFERENCES operation_step (step_id),
    target_ref              text        NOT NULL,
    desired_state           text        NOT NULL,
    success_probe           text        NOT NULL,
    effect_class            text        NOT NULL,
    state                   text        NOT NULL,
    fence                   bigint      NOT NULL DEFAULT 0,
    holder                  text,
    heartbeat_at            timestamptz,
    lease_expires_at        timestamptz,
    cancel_requested_at     timestamptz,
    attempt_count           integer     NOT NULL DEFAULT 0,
    terminal_observation_id text
);

CREATE UNIQUE INDEX target_intent_target ON target_intent (step_id, target_ref);
CREATE INDEX target_intent_claimable ON target_intent (state, lease_expires_at);

CREATE TABLE attempt (
    attempt_id     text        PRIMARY KEY,
    intent_id      text        NOT NULL REFERENCES target_intent (intent_id),
    fence          bigint      NOT NULL,
    state          text        NOT NULL,
    command_digest text        NOT NULL,
    issued_at      timestamptz NOT NULL DEFAULT now(),
    acked_at       timestamptz,
    result_at      timestamptz
);

CREATE UNIQUE INDEX attempt_fence ON attempt (intent_id, fence);

CREATE TABLE observation (
    observation_id    text        PRIMARY KEY,
    intent_id         text        NOT NULL REFERENCES target_intent (intent_id),
    attempt_id        text        REFERENCES attempt (attempt_id),
    source            text        NOT NULL,
    probe             text        NOT NULL,
    observed_state    text        NOT NULL,
    satisfies_success boolean     NOT NULL,
    evidence_digest   text,
    observed_at       timestamptz NOT NULL DEFAULT now(),
    terminal          boolean     NOT NULL DEFAULT false
);

CREATE INDEX observation_intent ON observation (intent_id, observed_at);

CREATE TABLE management_audit (
    audit_id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at      timestamptz NOT NULL DEFAULT now(),
    actor            text        NOT NULL,
    action           text        NOT NULL,
    object_type      text        NOT NULL,
    object_id        text        NOT NULL,
    prev_state       text,
    new_state        text,
    controller_epoch bigint      NOT NULL,
    detail           text,
    prev_hash        text,
    row_hash         text        NOT NULL
);

CREATE TABLE schema_migration (
    version    text        PRIMARY KEY,
    engine     text        NOT NULL,
    checksum   text        NOT NULL,
    applied_at timestamptz NOT NULL DEFAULT now()
);
