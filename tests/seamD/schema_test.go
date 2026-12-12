package seamd_test

import (
	"context"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	schemaCluster      = "cluster-a"
	legacyDefinition   = "zookeeper"
	legacyRole         = "zookeeper-voter"
	legacyInstance     = "zk1"
	legacyHost         = "hst-legacy-zk1"
	legacyHostName     = "zk1.example.test"
	legacyRenamed      = "zk1-renamed.example.test"
	legacyDigest       = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	legacyConfirmation = "operator@example"
	schemaDeferred     = "1700"
	schemaDeferredNext = "1710"
)

func createLedger(t *testing.T, db *store.DB) {
	t.Helper()

	statement := "CREATE TABLE IF NOT EXISTS schema_migration (version varchar(64) NOT NULL PRIMARY KEY, engine varchar(16) NOT NULL, checksum varchar(64) NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())"
	if db.Engine() == store.EngineMySQL {
		statement = "CREATE TABLE IF NOT EXISTS schema_migration (version varchar(64) NOT NULL PRIMARY KEY, engine varchar(16) NOT NULL, checksum varchar(64) NOT NULL, applied_at datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)) ENGINE = InnoDB"
	}
	mustExec(t, db, statement)
}

func recordVersion(t *testing.T, db *store.DB, version string) {
	t.Helper()

	for _, migration := range store.SchemaMigrations(db.Engine()) {
		if migration.Version != version {
			continue
		}
		mustExec(t, db, "INSERT INTO schema_migration (version, engine, checksum) VALUES (?, ?, ?)",
			version, string(db.Engine()), store.MigrationChecksum(migration))
		return
	}
	t.Fatalf("%s embeds no version %s", db.Engine(), version)
}

func seedCluster(t *testing.T, db *store.DB) {
	t.Helper()

	if err := exec(t, db, "INSERT INTO cluster (name) VALUES (?)", schemaCluster); err != nil {
		t.Fatalf("seed the cluster: %v", err)
	}
}

func seedHost(t *testing.T, db *store.DB, hostID, dnsName string) {
	t.Helper()

	if err := exec(t, db, "INSERT INTO host (host_id, cluster_name, dns_name, ssh_host_key_fingerprint, state) VALUES (?, ?, ?, ?, ?)",
		hostID, schemaCluster, dnsName, "SHA256:"+hostID, "enrolled"); err != nil {
		t.Fatalf("seed the host %s: %v", hostID, err)
	}
}

func seedIntendedRole(t *testing.T, db *store.DB, hostID, instance string) {
	t.Helper()

	if err := exec(t, db, "INSERT INTO host_intended_role (host_id, role, instance) VALUES (?, ?, ?)", hostID, legacyRole, instance); err != nil {
		t.Fatalf("seed the intended role of %s: %v", hostID, err)
	}
}

func seedChange(t *testing.T, db *store.DB) string {
	t.Helper()

	changeID := newID(t, "chg")
	if err := exec(t, db, `INSERT INTO configuration_change (change_id, cluster_name, definition_id, definition_major, role, version, rendered, diff, actor, effective)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, changeID, schemaCluster, legacyDefinition, 1, legacyRole, 1, "[]", "[]", legacyConfirmation, legacyConfirmation); err != nil {
		t.Fatalf("seed the change: %v", err)
	}
	return changeID
}

func seedLegacyState(t *testing.T, db *store.DB) string {
	t.Helper()

	seedCluster(t, db)
	seedHost(t, db, legacyHost, legacyHostName)
	seedIntendedRole(t, db, legacyHost, legacyInstance)
	changeID := seedChange(t, db)

	if err := exec(t, db, `INSERT INTO role_instance_state (cluster_name, host, service, definition_major, role, instance, state, observed_state, evidence_digest)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, schemaCluster, legacyHostName, legacyDefinition, 1, legacyRole, legacyInstance, "installed", "installed", legacyDigest); err != nil {
		t.Fatalf("seed the role instance state: %v", err)
	}
	if err := exec(t, db, `INSERT INTO configuration_instance_state (cluster_name, definition_id, definition_major, role, instance, host, version, desired, distributed, effective, report, evidence_digest)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, schemaCluster, legacyDefinition, 1, legacyRole, legacyInstance, legacyHostName, 1, "{}", "{}", "{}", "none", legacyDigest); err != nil {
		t.Fatalf("seed the configuration instance state: %v", err)
	}
	if err := exec(t, db, `INSERT INTO configuration_drift (drift_id, cluster_name, definition_id, definition_major, role, instance, host, path, version, expected_digest, observed_digest, state, change_id, approved_by, approved_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, newID(t, "drf"), schemaCluster, legacyDefinition, 1, legacyRole, legacyInstance, legacyHostName,
		"/etc/zookeeper/zookeeper-voter/conf/zoo.cfg", 1, legacyDigest, legacyDigest, "open", changeID, legacyConfirmation, time.Now().UTC()); err != nil {
		t.Fatalf("seed the drift record: %v", err)
	}
	if err := exec(t, db, `INSERT INTO configuration_native_snippet (snippet_id, cluster_name, definition_id, definition_major, role, instance, snippet_key, layer, snippet_value, value_digest, actor)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, newID(t, "snp"), schemaCluster, legacyDefinition, 1, legacyRole, legacyInstance, "clientPort", "native", "2181", legacyDigest, legacyConfirmation); err != nil {
		t.Fatalf("seed the native snippet: %v", err)
	}
	return changeID
}

func TestALegacyDatabaseCarriesItsStateOntoTheHostIdentity(t *testing.T) {
	t.Parallel()

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		db := database.Open(t)
		ctx := context.Background()

		createLedger(t, db)
		recordVersion(t, db, schemaDeferred)
		recordVersion(t, db, schemaDeferredNext)
		if err := store.Migrate(ctx, db); err != nil {
			t.Fatalf("migrate the %s database to the legacy schema: %v", database.Engine, err)
		}

		seedLegacyState(t, db)

		mustExec(t, db, "DELETE FROM schema_migration WHERE version = ?", schemaDeferred)
		mustExec(t, db, "DELETE FROM schema_migration WHERE version = ?", schemaDeferredNext)
		if err := store.Migrate(ctx, db); err != nil {
			t.Fatalf("migrate the populated legacy database: %v", err)
		}

		var hostID, definition string
		if err := db.SQL().QueryRowContext(ctx, db.Rebind(`SELECT host_id, definition_id FROM role_instance_state WHERE instance = ?`), legacyInstance).Scan(&hostID, &definition); err != nil {
			t.Fatalf("read the migrated role instance state: %v", err)
		}
		if hostID != legacyHost {
			t.Fatalf("the role instance state carries the host %q, want %q", hostID, legacyHost)
		}
		if definition != legacyDefinition {
			t.Fatalf("the role instance state names the definition %q, want %q", definition, legacyDefinition)
		}

		for _, table := range []string{"role_instance_state", "configuration_instance_state", "configuration_drift"} {
			var carried string
			if err := db.SQL().QueryRowContext(ctx, db.Rebind("SELECT host_id FROM "+table+" WHERE host_id = ?"), legacyHost).Scan(&carried); err != nil {
				t.Fatalf("%s carries no row for the host identity: %v", table, err)
			}
			var dnsName string
			if err := db.SQL().QueryRowContext(ctx, "SELECT host FROM "+table).Scan(&dnsName); err == nil {
				t.Fatalf("%s still keys on the DNS name %q", table, dnsName)
			}
		}

		var snippetHost, confirmedBy string
		var confirmedAt time.Time
		if err := db.SQL().QueryRowContext(ctx, db.Rebind("SELECT host_id FROM configuration_native_snippet WHERE snippet_key = ?"), "clientPort").Scan(&snippetHost); err != nil {
			t.Fatalf("read the migrated native snippet: %v", err)
		}
		if snippetHost != legacyHost {
			t.Fatalf("the native snippet carries the host %q, want %q", snippetHost, legacyHost)
		}
		if err := db.SQL().QueryRowContext(ctx, "SELECT confirmed_by, confirmed_at FROM configuration_drift").Scan(&confirmedBy, &confirmedAt); err != nil {
			t.Fatalf("read the migrated drift record: %v", err)
		}
		if confirmedBy != legacyConfirmation || confirmedAt.IsZero() {
			t.Fatalf("the drift record carries the confirmation %q at %v, want the recorded approval carried over", confirmedBy, confirmedAt)
		}

		mustExec(t, db, "UPDATE host SET dns_name = ? WHERE host_id = ?", legacyRenamed, legacyHost)
		var resolved string
		if err := db.SQL().QueryRowContext(ctx, db.Rebind(`SELECT h.dns_name FROM role_instance_state s JOIN host h ON h.host_id = s.host_id WHERE s.host_id = ?`), legacyHost).Scan(&resolved); err != nil {
			t.Fatalf("resolve the state to its host: %v", err)
		}
		if resolved != legacyRenamed {
			t.Fatalf("the state resolves to %q, want the host's current DNS name %q", resolved, legacyRenamed)
		}
	})
}
