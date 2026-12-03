ALTER TABLE operation ADD COLUMN IF NOT EXISTS request_digest varchar(64) NOT NULL DEFAULT '';

ALTER TABLE target_intent ADD COLUMN IF NOT EXISTS service varchar(255) NOT NULL DEFAULT '';

ALTER TABLE target_intent ADD COLUMN IF NOT EXISTS host varchar(255) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS target_intent_service_host ON target_intent (service, host);
