ALTER TABLE target_intent ADD COLUMN IF NOT EXISTS command text;

ALTER TABLE target_intent ADD COLUMN IF NOT EXISTS stdin text;
