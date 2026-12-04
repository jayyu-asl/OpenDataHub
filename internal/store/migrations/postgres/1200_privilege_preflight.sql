ALTER TABLE target_intent ADD COLUMN IF NOT EXISTS preflight_refusal varchar(64) NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS host_privilege_report (
    host_id     varchar(64)  NOT NULL PRIMARY KEY,
    account     varchar(255) NOT NULL,
    state       varchar(32)  NOT NULL CHECK (state IN ('listed', 'no_effective_privileges', 'listing_unreadable')),
    granted     text         NOT NULL,
    recorded_at timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT host_privilege_report_host FOREIGN KEY (host_id) REFERENCES host (host_id)
);

CREATE TABLE IF NOT EXISTS host_privilege_gap (
    gap_id   varchar(64)  NOT NULL PRIMARY KEY,
    host_id  varchar(64)  NOT NULL,
    role     varchar(255) NOT NULL,
    instance varchar(255) NOT NULL DEFAULT '',
    entry    varchar(512) NOT NULL DEFAULT '',
    account  varchar(255) NOT NULL DEFAULT '',
    reason   varchar(64)  NOT NULL,
    CONSTRAINT host_privilege_gap_report FOREIGN KEY (host_id) REFERENCES host_privilege_report (host_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS host_privilege_gap_host ON host_privilege_gap (host_id, role, instance);
