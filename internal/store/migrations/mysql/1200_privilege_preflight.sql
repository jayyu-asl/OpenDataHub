SET @odh_target_intent_preflight_refusal = (SELECT IF(COUNT(*) = 0, CONCAT('ALTER TABLE target_intent ADD COLUMN preflight_refusal varchar(64) NOT NULL DEFAULT ', CHAR(39), CHAR(39)), 'SELECT 1') FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'target_intent' AND COLUMN_NAME = 'preflight_refusal');
PREPARE odh_target_intent_preflight_refusal_stmt FROM @odh_target_intent_preflight_refusal;
EXECUTE odh_target_intent_preflight_refusal_stmt;
DEALLOCATE PREPARE odh_target_intent_preflight_refusal_stmt;

CREATE TABLE IF NOT EXISTS host_privilege_report (
    host_id     varchar(64)  NOT NULL PRIMARY KEY,
    account     varchar(255) NOT NULL,
    state       varchar(32)  NOT NULL CHECK (state IN ('listed', 'no_effective_privileges', 'listing_unreadable')),
    granted     text         NOT NULL,
    recorded_at datetime(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    CONSTRAINT host_privilege_report_host_reference FOREIGN KEY (host_id) REFERENCES host (host_id)
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS host_privilege_gap (
    gap_id   varchar(64)  NOT NULL PRIMARY KEY,
    host_id  varchar(64)  NOT NULL,
    role     varchar(255) NOT NULL,
    instance varchar(255) NOT NULL DEFAULT '',
    entry    varchar(512) NOT NULL DEFAULT '',
    account  varchar(255) NOT NULL DEFAULT '',
    reason   varchar(64)  NOT NULL,
    CONSTRAINT host_privilege_gap_report_reference FOREIGN KEY (host_id) REFERENCES host_privilege_report (host_id) ON DELETE CASCADE,
    KEY host_privilege_gap_host (host_id, role, instance)
) ENGINE = InnoDB;
