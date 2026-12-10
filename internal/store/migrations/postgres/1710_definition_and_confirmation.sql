ALTER TABLE role_instance_state RENAME COLUMN service TO definition_id;

ALTER TABLE configuration_drift RENAME COLUMN approved_by TO confirmed_by;

ALTER TABLE configuration_drift RENAME COLUMN approved_at TO confirmed_at;
