CREATE TABLE IF NOT EXISTS agent_watermark (
    agent_id            varchar(64) NOT NULL PRIMARY KEY,
    evicted_through_seq bigint      NOT NULL DEFAULT 0,
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT agent_watermark_sequence_present CHECK (evicted_through_seq >= 0)
);
