ALTER TABLE observation ADD COLUMN IF NOT EXISTS exit_status integer NOT NULL DEFAULT 0;

ALTER TABLE observation ADD COLUMN IF NOT EXISTS stdout text;

ALTER TABLE observation ADD COLUMN IF NOT EXISTS stderr text;

ALTER TABLE observation ADD COLUMN IF NOT EXISTS stdout_truncated boolean NOT NULL DEFAULT false;

ALTER TABLE observation ADD COLUMN IF NOT EXISTS stderr_truncated boolean NOT NULL DEFAULT false;
