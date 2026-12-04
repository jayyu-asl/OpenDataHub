CREATE TABLE IF NOT EXISTS bundle_activation (
    activation_id     varchar(64)  NOT NULL PRIMARY KEY,
    host_id           varchar(64)  NOT NULL,
    bundle_id         varchar(255) NOT NULL,
    identity          varchar(128) NOT NULL,
    selected          boolean      NOT NULL DEFAULT false,
    recovery_required boolean      NOT NULL DEFAULT false,
    created_at        timestamptz  NOT NULL DEFAULT now(),
    updated_at        timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT bundle_activation_once UNIQUE (host_id, bundle_id),
    CONSTRAINT bundle_activation_host FOREIGN KEY (host_id) REFERENCES host (host_id)
);

CREATE TABLE IF NOT EXISTS bundle_activation_state (
    state_id      varchar(64)  NOT NULL PRIMARY KEY,
    activation_id varchar(64)  NOT NULL,
    state         varchar(32)  NOT NULL,
    reached_at    timestamptz  NOT NULL DEFAULT now(),
    reached_by    varchar(255) NOT NULL,
    evidence      text         NOT NULL,
    CONSTRAINT bundle_activation_state_once UNIQUE (activation_id, state),
    CONSTRAINT bundle_activation_state_admitted CHECK (state IN ('downloaded', 'verified', 'distributed_staged', 'selected_active', 'actually_running', 'validated')),
    CONSTRAINT bundle_activation_state_activation FOREIGN KEY (activation_id) REFERENCES bundle_activation (activation_id)
);

CREATE INDEX IF NOT EXISTS bundle_activation_state_activation ON bundle_activation_state (activation_id, state);
