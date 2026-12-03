ALTER TABLE target_intent ADD COLUMN IF NOT EXISTS retry_count integer NOT NULL DEFAULT 0;
