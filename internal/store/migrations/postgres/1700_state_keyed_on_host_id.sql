ALTER TABLE role_instance_state ADD COLUMN IF NOT EXISTS host_id varchar(64);

UPDATE role_instance_state s SET host_id = h.host_id FROM host h WHERE h.cluster_name = s.cluster_name AND h.dns_name = s.host;

DELETE FROM role_instance_state WHERE host_id IS NULL;

ALTER TABLE role_instance_state ALTER COLUMN host_id SET NOT NULL;

ALTER TABLE role_instance_state DROP CONSTRAINT IF EXISTS role_instance_state_pkey;

ALTER TABLE role_instance_state DROP COLUMN IF EXISTS host;

ALTER TABLE role_instance_state ADD CONSTRAINT role_instance_state_pkey PRIMARY KEY (cluster_name, host_id, service, definition_major, role, instance);

ALTER TABLE role_instance_state DROP CONSTRAINT IF EXISTS role_instance_state_host;

ALTER TABLE role_instance_state ADD CONSTRAINT role_instance_state_host FOREIGN KEY (host_id) REFERENCES host (host_id);

ALTER TABLE configuration_instance_state ADD COLUMN IF NOT EXISTS host_id varchar(64);

UPDATE configuration_instance_state s SET host_id = h.host_id FROM host h WHERE h.cluster_name = s.cluster_name AND h.dns_name = s.host;

DELETE FROM configuration_instance_state WHERE host_id IS NULL;

ALTER TABLE configuration_instance_state ALTER COLUMN host_id SET NOT NULL;

ALTER TABLE configuration_instance_state DROP COLUMN IF EXISTS host;

ALTER TABLE configuration_instance_state DROP CONSTRAINT IF EXISTS configuration_instance_state_host;

ALTER TABLE configuration_instance_state ADD CONSTRAINT configuration_instance_state_host FOREIGN KEY (host_id) REFERENCES host (host_id);

ALTER TABLE configuration_drift ADD COLUMN IF NOT EXISTS host_id varchar(64);

UPDATE configuration_drift s SET host_id = h.host_id FROM host h WHERE h.cluster_name = s.cluster_name AND h.dns_name = s.host;

DELETE FROM configuration_drift WHERE host_id IS NULL;

ALTER TABLE configuration_drift ALTER COLUMN host_id SET NOT NULL;

ALTER TABLE configuration_drift DROP COLUMN IF EXISTS host;

ALTER TABLE configuration_drift DROP CONSTRAINT IF EXISTS configuration_drift_host;

ALTER TABLE configuration_drift ADD CONSTRAINT configuration_drift_host FOREIGN KEY (host_id) REFERENCES host (host_id);

ALTER TABLE configuration_native_snippet ADD COLUMN IF NOT EXISTS host_id varchar(64);

UPDATE configuration_native_snippet n SET host_id = h.host_id FROM host_intended_role i JOIN host h ON h.host_id = i.host_id WHERE i.role = n.role AND i.instance = n.instance AND h.cluster_name = n.cluster_name;

DELETE FROM configuration_native_snippet WHERE host_id IS NULL;

ALTER TABLE configuration_native_snippet ALTER COLUMN host_id SET NOT NULL;

ALTER TABLE configuration_native_snippet DROP CONSTRAINT IF EXISTS configuration_native_snippet_once;

ALTER TABLE configuration_native_snippet ADD CONSTRAINT configuration_native_snippet_once UNIQUE (cluster_name, definition_id, definition_major, role, host_id, instance, snippet_key);

ALTER TABLE configuration_native_snippet DROP CONSTRAINT IF EXISTS configuration_native_snippet_host;

ALTER TABLE configuration_native_snippet ADD CONSTRAINT configuration_native_snippet_host FOREIGN KEY (host_id) REFERENCES host (host_id);
