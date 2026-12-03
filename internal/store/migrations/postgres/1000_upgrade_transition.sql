CREATE TABLE IF NOT EXISTS upgrade_transition (
    transition_id   varchar(64) NOT NULL PRIMARY KEY,
    started_at      timestamptz NOT NULL DEFAULT now(),
    agent_version   varchar(64) NOT NULL,
    manager_version varchar(64) NOT NULL,
    state           varchar(32) NOT NULL CHECK (state IN ('open', 'expired', 'closed')),
    closed_at       timestamptz
);

CREATE UNIQUE INDEX IF NOT EXISTS upgrade_transition_single_open ON upgrade_transition (state) WHERE state = 'open';
