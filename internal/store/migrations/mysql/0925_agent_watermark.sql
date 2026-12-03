CREATE TABLE IF NOT EXISTS agent_watermark (
    agent_id            varchar(64) NOT NULL PRIMARY KEY,
    evicted_through_seq bigint      NOT NULL DEFAULT 0,
    updated_at          datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    CONSTRAINT agent_watermark_sequence_present CHECK (evicted_through_seq >= 0)
) ENGINE = InnoDB;
