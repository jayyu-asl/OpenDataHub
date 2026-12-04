ALTER TABLE attempt ADD COLUMN IF NOT EXISTS refusal_operation varchar(64) NOT NULL DEFAULT '';

ALTER TABLE attempt ADD COLUMN IF NOT EXISTS refusal_command varchar(512) NOT NULL DEFAULT '';

ALTER TABLE attempt ADD COLUMN IF NOT EXISTS refusal_missing_list varchar(255) NOT NULL DEFAULT '';
