ALTER TABLE attempt ADD COLUMN IF NOT EXISTS refusal_kind varchar(32) NOT NULL DEFAULT '' CHECK (refusal_kind IN ('', 'policy_refused', 'command_failed', 'wrong_target_state'));

ALTER TABLE target_intent ADD COLUMN IF NOT EXISTS last_attempt_id varchar(64);

CREATE INDEX IF NOT EXISTS target_intent_last_attempt ON target_intent (last_attempt_id);
