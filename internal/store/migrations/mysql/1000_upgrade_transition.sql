CREATE TABLE IF NOT EXISTS upgrade_transition (
    transition_id   varchar(64) NOT NULL PRIMARY KEY,
    started_at      datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    agent_version   varchar(64) NOT NULL,
    manager_version varchar(64) NOT NULL,
    state           varchar(32) NOT NULL,
    closed_at       datetime(6),
    open_marker     tinyint GENERATED ALWAYS AS (CASE WHEN state = 'open' THEN 1 ELSE NULL END) STORED,
    CONSTRAINT upgrade_transition_state CHECK (state IN ('open', 'expired', 'closed')),
    CONSTRAINT upgrade_transition_single_open UNIQUE (open_marker)
) ENGINE = InnoDB;
