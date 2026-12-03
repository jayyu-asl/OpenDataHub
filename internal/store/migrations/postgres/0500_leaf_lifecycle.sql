ALTER TABLE agent_certificate ADD COLUMN IF NOT EXISTS generation integer NOT NULL DEFAULT 0;

ALTER TABLE agent_certificate ADD COLUMN IF NOT EXISTS superseded_at timestamptz;

ALTER TABLE host ADD COLUMN IF NOT EXISTS revoked_at timestamptz;

ALTER TABLE host DROP CONSTRAINT IF EXISTS host_state_check;

ALTER TABLE host DROP CONSTRAINT IF EXISTS host_state_valid;

ALTER TABLE host ADD CONSTRAINT host_state_valid CHECK (state IN ('inventory', 'enrolled', 'revoked'));
