package seamd_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type seamCase struct {
	Name string
	Run  func(t *testing.T, db *store.DB)
}

var semanticCases = []seamCase{
	{
		Name: "a step rejects an unknown operation",
		Run: func(t *testing.T, db *store.DB) {
			step := newID(t, "step")
			if err := insertStep(t, db, step, newID(t, "op"), 1); err == nil {
				t.Fatal("the step was accepted without its operation")
			}
			if n := count(t, db, "SELECT count(*) FROM operation_step WHERE step_id = ?", step); n != 0 {
				t.Fatalf("rows = %d, want 0", n)
			}
		},
	},
	{
		Name: "a target intent rejects an unknown step",
		Run: func(t *testing.T, db *store.DB) {
			intent := newID(t, "intent")
			if err := insertIntent(t, db, intent, newID(t, "step"), "host-a/datanode"); err == nil {
				t.Fatal("the target intent was accepted without its step")
			}
			if n := count(t, db, "SELECT count(*) FROM target_intent WHERE intent_id = ?", intent); n != 0 {
				t.Fatalf("rows = %d, want 0", n)
			}
		},
	},
	{
		Name: "an attempt rejects an unknown target intent",
		Run: func(t *testing.T, db *store.DB) {
			attempt := newID(t, "attempt")
			if err := insertAttempt(t, db, attempt, newID(t, "intent"), 1); err == nil {
				t.Fatal("the attempt was accepted without its target intent")
			}
			if n := count(t, db, "SELECT count(*) FROM attempt WHERE attempt_id = ?", attempt); n != 0 {
				t.Fatalf("rows = %d, want 0", n)
			}
		},
	},
	{
		Name: "an observation rejects an unknown target intent",
		Run: func(t *testing.T, db *store.DB) {
			observation := newID(t, "observation")
			if err := insertObservation(t, db, observation, newID(t, "intent"), nil, true); err == nil {
				t.Fatal("the observation was accepted without its target intent")
			}
			if n := count(t, db, "SELECT count(*) FROM observation WHERE observation_id = ?", observation); n != 0 {
				t.Fatalf("rows = %d, want 0", n)
			}
		},
	},
	{
		Name: "an observation records a null attempt",
		Run: func(t *testing.T, db *store.DB) {
			rows := seed(t, db)
			observation := newID(t, "observation")
			if err := insertObservation(t, db, observation, rows.Intent, nil, true); err != nil {
				t.Fatalf("the observation without an attempt was rejected: %v", err)
			}
			if err := insertObservation(t, db, newID(t, "observation"), rows.Intent, rows.Attempt, true); err != nil {
				t.Fatalf("the observation with its attempt was rejected: %v", err)
			}
			if err := insertObservation(t, db, newID(t, "observation"), rows.Intent, newID(t, "attempt"), true); err == nil {
				t.Fatal("the observation was accepted with an unknown attempt")
			}
		},
	},
	{
		Name: "the operation idempotency key is unique",
		Run: func(t *testing.T, db *store.DB) {
			key := newID(t, "key")
			if err := insertOperation(t, db, newID(t, "op"), key); err != nil {
				t.Fatalf("insert the first operation: %v", err)
			}
			err := insertOperation(t, db, newID(t, "op"), key)
			if err == nil {
				t.Fatal("a second operation reused the idempotency key")
			}
			if !store.IsDuplicateKey(err) {
				t.Fatalf("err = %v, want a duplicate key", err)
			}
			if n := count(t, db, "SELECT count(*) FROM operation WHERE idempotency_key = ?", key); n != 1 {
				t.Fatalf("rows = %d, want 1", n)
			}
		},
	},
	{
		Name: "a target intent is unique per step and target",
		Run: func(t *testing.T, db *store.DB) {
			rows := seed(t, db)
			err := insertIntent(t, db, newID(t, "intent"), rows.Step, "host-a/datanode")
			if err == nil {
				t.Fatal("a second target intent was accepted for the same step and target")
			}
			if !store.IsDuplicateKey(err) {
				t.Fatalf("err = %v, want a duplicate key", err)
			}
			if err := insertIntent(t, db, newID(t, "intent"), rows.Step, "host-b/datanode"); err != nil {
				t.Fatalf("a second target was rejected: %v", err)
			}
		},
	},
	{
		Name: "an attempt is unique per target intent and fence",
		Run: func(t *testing.T, db *store.DB) {
			rows := seed(t, db)
			err := insertAttempt(t, db, newID(t, "attempt"), rows.Intent, 1)
			if err == nil {
				t.Fatal("a second attempt was accepted under the same fencing value")
			}
			if !store.IsDuplicateKey(err) {
				t.Fatalf("err = %v, want a duplicate key", err)
			}
			if err := insertAttempt(t, db, newID(t, "attempt"), rows.Intent, 2); err != nil {
				t.Fatalf("the next fencing value was rejected: %v", err)
			}
		},
	},
	{
		Name: "a step ordinal is unique per operation",
		Run: func(t *testing.T, db *store.DB) {
			rows := seed(t, db)
			err := insertStep(t, db, newID(t, "step"), rows.Operation, 1)
			if err == nil {
				t.Fatal("a second step was accepted at the same ordinal")
			}
			if !store.IsDuplicateKey(err) {
				t.Fatalf("err = %v, want a duplicate key", err)
			}
			if err := insertStep(t, db, newID(t, "step"), rows.Operation, 2); err != nil {
				t.Fatalf("the next ordinal was rejected: %v", err)
			}
		},
	},
	{
		Name: "an operation holds only the declared states",
		Run: func(t *testing.T, db *store.DB) {
			rows := seed(t, db)
			for _, state := range []string{"approved", "running", "cancelling", "completed", "failed", "unresolved", "cancelled"} {
				if err := exec(t, db, "UPDATE operation SET state = ? WHERE operation_id = ?", state, rows.Operation); err != nil {
					t.Fatalf("state %q was rejected: %v", state, err)
				}
			}
			if err := exec(t, db, "UPDATE operation SET state = ? WHERE operation_id = ?", "pending", rows.Operation); err == nil {
				t.Fatal("the operation accepted a state outside the contract")
			}
		},
	},
	{
		Name: "a target intent holds only the declared states",
		Run: func(t *testing.T, db *store.DB) {
			rows := seed(t, db)
			for _, state := range []string{"not_run", "claimed", "executing", "completed", "failed", "unresolved", "cancelling", "cancelled"} {
				if err := exec(t, db, "UPDATE target_intent SET state = ? WHERE intent_id = ?", state, rows.Intent); err != nil {
					t.Fatalf("state %q was rejected: %v", state, err)
				}
			}
			if err := exec(t, db, "UPDATE target_intent SET state = ? WHERE intent_id = ?", "pending", rows.Intent); err == nil {
				t.Fatal("the target intent accepted a state outside the contract")
			}
		},
	},
	{
		Name: "an attempt holds only the declared states",
		Run: func(t *testing.T, db *store.DB) {
			rows := seed(t, db)
			for _, state := range []string{"issued", "acked", "result_received", "abandoned", "superseded"} {
				if err := exec(t, db, "UPDATE attempt SET state = ? WHERE attempt_id = ?", state, rows.Attempt); err != nil {
					t.Fatalf("state %q was rejected: %v", state, err)
				}
			}
			if err := exec(t, db, "UPDATE attempt SET state = ? WHERE attempt_id = ?", "pending", rows.Attempt); err == nil {
				t.Fatal("the attempt accepted a state outside the contract")
			}
		},
	},
	{
		Name: "a target intent holds only the declared effect classes",
		Run: func(t *testing.T, db *store.DB) {
			rows := seed(t, db)
			for _, class := range []string{"safely_retransmittable", "observe_first", "non_retryable"} {
				if err := exec(t, db, "UPDATE target_intent SET effect_class = ? WHERE intent_id = ?", class, rows.Intent); err != nil {
					t.Fatalf("effect class %q was rejected: %v", class, err)
				}
			}
			if err := exec(t, db, "UPDATE target_intent SET effect_class = ? WHERE intent_id = ?", "idempotent", rows.Intent); err == nil {
				t.Fatal("the target intent accepted an effect class outside the contract")
			}
		},
	},
	{
		Name: "the controller epoch is one row",
		Run: func(t *testing.T, db *store.DB) {
			mustExec(t, db, "INSERT INTO controller_epoch (epoch_id, epoch_value, holder, heartbeat_at, expires_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6))", 1, 1, "controller-a")
			err := exec(t, db, "INSERT INTO controller_epoch (epoch_id, epoch_value, holder, heartbeat_at, expires_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6))", 2, 1, "controller-b")
			if err == nil {
				t.Fatal("a second controller epoch row was accepted")
			}
			if n := count(t, db, "SELECT count(*) FROM controller_epoch"); n != 1 {
				t.Fatalf("rows = %d, want 1", n)
			}
		},
	},
	{
		Name: "the management audit generates its identifier and requires a row hash",
		Run: func(t *testing.T, db *store.DB) {
			for range 2 {
				mustExec(t, db, "INSERT INTO management_audit (actor, action, object_type, object_id, controller_epoch, row_hash) VALUES (?, ?, ?, ?, ?, ?)",
					"operator", "operation.approve", "operation", "op-1", 1, strings.Repeat("f", 64))
			}

			var identifiers []int64
			rows, err := db.SQL().QueryContext(context.Background(), "SELECT audit_id FROM management_audit ORDER BY audit_id")
			if err != nil {
				t.Fatalf("read the audit identifiers: %v", err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var identifier int64
				if err := rows.Scan(&identifier); err != nil {
					t.Fatalf("read an audit identifier: %v", err)
				}
				identifiers = append(identifiers, identifier)
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("read the audit identifiers: %v", err)
			}
			if len(identifiers) != 2 || identifiers[0] <= 0 || identifiers[1] <= identifiers[0] {
				t.Fatalf("audit identifiers = %v, want two generated values in order", identifiers)
			}

			if err := exec(t, db, "INSERT INTO management_audit (actor, action, object_type, object_id, controller_epoch) VALUES (?, ?, ?, ?, ?)",
				"operator", "operation.approve", "operation", "op-2", 1); err == nil {
				t.Fatal("the audit accepted a row without a row hash")
			}
			if err := exec(t, db, "INSERT INTO management_audit (actor, action, object_type, object_id, row_hash) VALUES (?, ?, ?, ?, ?)",
				"operator", "operation.approve", "operation", "op-3", strings.Repeat("f", 64)); err == nil {
				t.Fatal("the audit accepted a row without a controller epoch")
			}
		},
	},
	{
		Name: "the ledger records the engine and the checksum of every applied version",
		Run: func(t *testing.T, db *store.DB) {
			migrations := store.SchemaMigrations(db.Engine())
			recorded := ledger(t, db)
			if len(recorded) != len(migrations) {
				t.Fatalf("ledger rows = %d, want %d", len(recorded), len(migrations))
			}
			for index, row := range recorded {
				if row.Version != migrations[index].Version {
					t.Fatalf("row %d version = %s, want %s", index, row.Version, migrations[index].Version)
				}
				if row.Engine != string(db.Engine()) {
					t.Fatalf("version %s engine = %s, want %s", row.Version, row.Engine, db.Engine())
				}
				if row.Checksum != embeddedChecksum(t, db.Engine(), row.Version) {
					t.Fatalf("version %s checksum = %s, want the checksum of the embedded file", row.Version, row.Checksum)
				}
				if row.AppliedAt.IsZero() {
					t.Fatalf("version %s applied_at is zero", row.Version)
				}
			}
		},
	},
	{
		Name: "the audit chain migration reapplies over an existing index",
		Run: func(t *testing.T, db *store.DB) {
			mustExec(t, db, "DELETE FROM schema_migration WHERE version = ?", "0100")
			if err := store.Migrate(context.Background(), db); err != nil {
				t.Fatalf("reapply the audit chain version: %v", err)
			}

			recorded := false
			for _, row := range ledger(t, db) {
				if row.Version != "0100" {
					continue
				}
				recorded = true
				if row.Checksum != embeddedChecksum(t, db.Engine(), "0100") {
					t.Fatalf("version 0100 checksum = %s", row.Checksum)
				}
			}
			if !recorded {
				t.Fatal("version 0100 was not recorded after the reapply")
			}

			mustExec(t, db, "INSERT INTO management_audit (actor, action, object_type, object_id, controller_epoch, prev_hash, row_hash) VALUES (?, ?, ?, ?, ?, ?, ?)",
				"operator", "operation.approve", "operation", "op-1", 1, "", strings.Repeat("a", 64))
			err := exec(t, db, "INSERT INTO management_audit (actor, action, object_type, object_id, controller_epoch, prev_hash, row_hash) VALUES (?, ?, ?, ?, ?, ?, ?)",
				"operator", "operation.approve", "operation", "op-2", 1, "", strings.Repeat("b", 64))
			if err == nil {
				t.Fatal("the chain accepted a second row with the same previous hash")
			}
			if !store.IsDuplicateKey(err) {
				t.Fatalf("err = %v, want a duplicate key", err)
			}
		},
	},
	{
		Name: "migrating twice is a no-op",
		Run: func(t *testing.T, db *store.DB) {
			before := ledgerSummary(ledger(t, db))
			if err := store.Migrate(context.Background(), db); err != nil {
				t.Fatalf("migrate a migrated database: %v", err)
			}
			after := ledgerSummary(ledger(t, db))
			if strings.Join(before, "\n") != strings.Join(after, "\n") {
				t.Fatalf("the ledger moved:\n%s\nwanted\n%s", strings.Join(after, "\n"), strings.Join(before, "\n"))
			}
		},
	},
	{
		Name: "a checksum mismatch is refused",
		Run: func(t *testing.T, db *store.DB) {
			mustExec(t, db, "UPDATE schema_migration SET checksum = ? WHERE version = ?", strings.Repeat("d", 64), "0001")
			err := store.Migrate(context.Background(), db)
			if err == nil {
				t.Fatal("the migration accepted a changed checksum")
			}
			if !errors.Is(err, store.ErrSchemaChecksum) {
				t.Fatalf("err = %v, want ErrSchemaChecksum", err)
			}
			if err.Error() != "store: checksum mismatch for version 0001" {
				t.Fatalf("reason = %q", err)
			}
		},
	},
	{
		Name: "an unknown recorded version is refused",
		Run: func(t *testing.T, db *store.DB) {
			mustExec(t, db, "INSERT INTO schema_migration (version, engine, checksum) VALUES (?, ?, ?)", "0009", string(db.Engine()), strings.Repeat("e", 64))
			err := store.Migrate(context.Background(), db)
			if err == nil {
				t.Fatal("the migration accepted a recorded version without a file")
			}
			if !errors.Is(err, store.ErrSchemaVersionUnknown) {
				t.Fatalf("err = %v, want ErrSchemaVersionUnknown", err)
			}
			if err.Error() != "store: unknown schema version 0009" {
				t.Fatalf("reason = %q", err)
			}
		},
	},
	{
		Name: "an engine mismatch is refused",
		Run: func(t *testing.T, db *store.DB) {
			other := store.EngineMySQL
			if db.Engine() == store.EngineMySQL {
				other = store.EnginePostgres
			}
			mustExec(t, db, "UPDATE schema_migration SET engine = ?", string(other))
			err := store.Migrate(context.Background(), db)
			if err == nil {
				t.Fatal("the migration accepted a ledger written by another engine")
			}
			if !errors.Is(err, store.ErrSchemaEngine) {
				t.Fatalf("err = %v, want ErrSchemaEngine", err)
			}
			want := "store: engine mismatch: recorded " + string(other) + ", connected " + string(db.Engine())
			if err.Error() != want {
				t.Fatalf("reason = %q, want %q", err, want)
			}
		},
	},
	{
		Name: "a malformed recorded row is refused",
		Run: func(t *testing.T, db *store.DB) {
			mustExec(t, db, "UPDATE schema_migration SET checksum = ? WHERE version = ?", "not-a-digest", "0001")
			err := store.Migrate(context.Background(), db)
			if err == nil {
				t.Fatal("the migration accepted a malformed ledger row")
			}
			if !errors.Is(err, store.ErrSchemaRow) {
				t.Fatalf("err = %v, want ErrSchemaRow", err)
			}
			if !strings.Contains(err.Error(), "store: malformed schema_migration row for version 0001") {
				t.Fatalf("reason = %q", err)
			}
		},
	},
	{
		Name: "the database clock is UTC",
		Run: func(t *testing.T, db *store.DB) {
			now, err := db.Now(context.Background())
			if err != nil {
				t.Fatalf("read the database clock: %v", err)
			}
			if now.Location() != time.UTC {
				t.Fatalf("the database clock is in %s, want UTC", now.Location())
			}

			rows := seed(t, db)
			var createdAt time.Time
			if err := db.SQL().QueryRowContext(context.Background(), db.Rebind("SELECT created_at FROM operation WHERE operation_id = ?"), rows.Operation).Scan(&createdAt); err != nil {
				t.Fatalf("read the recorded time: %v", err)
			}
			if delta := createdAt.UTC().Sub(now); delta > time.Minute || delta < -time.Minute {
				t.Fatalf("a timestamp defaulted by the database is %s away from the database clock", delta)
			}
		},
	},
	{
		Name: "a state row carries the host's identity and not its DNS name",
		Run: func(t *testing.T, db *store.DB) {
			seedCluster(t, db)
			seedHost(t, db, legacyHost, legacyHostName)
			seedIntendedRole(t, db, legacyHost, legacyInstance)
			changeID := seedChange(t, db)

			rows := []struct {
				name   string
				table  string
				insert string
				values func(hostID string) []any
			}{
				{
					name:  "role instance state",
					table: "role_instance_state",
					insert: `INSERT INTO role_instance_state (cluster_name, host_id, definition_id, definition_major, role, instance, state, observed_state, evidence_digest)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					values: func(hostID string) []any {
						return []any{schemaCluster, hostID, legacyDefinition, 1, legacyRole, legacyInstance, "installed", "installed", legacyDigest}
					},
				},
				{
					name:  "configuration instance state",
					table: "configuration_instance_state",
					insert: `INSERT INTO configuration_instance_state (cluster_name, definition_id, definition_major, role, instance, host_id, version, desired, distributed, effective, report, evidence_digest)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					values: func(hostID string) []any {
						return []any{schemaCluster, legacyDefinition, 1, legacyRole, legacyInstance, hostID, 1, "{}", "{}", "{}", "none", legacyDigest}
					},
				},
				{
					name:  "drift record",
					table: "configuration_drift",
					insert: `INSERT INTO configuration_drift (drift_id, cluster_name, definition_id, definition_major, role, instance, host_id, path, version, expected_digest, observed_digest, state, change_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					values: func(hostID string) []any {
						return []any{newID(t, "drf"), schemaCluster, legacyDefinition, 1, legacyRole, legacyInstance, hostID, "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg", 1, legacyDigest, legacyDigest, "open", changeID}
					},
				},
				{
					name:  "native snippet",
					table: "configuration_native_snippet",
					insert: `INSERT INTO configuration_native_snippet (snippet_id, cluster_name, definition_id, definition_major, role, instance, host_id, snippet_key, layer, snippet_value, value_digest, actor)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					values: func(hostID string) []any {
						return []any{newID(t, "snp"), schemaCluster, legacyDefinition, 1, legacyRole, legacyInstance, hostID, "clientPort", "native", "2181", legacyDigest, legacyConfirmation}
					},
				},
			}

			for _, row := range rows {
				if err := exec(t, db, row.insert, row.values(legacyHost)...); err != nil {
					t.Fatalf("the %s was rejected for a host the inventory carries: %v", row.name, err)
				}
				if err := exec(t, db, row.insert, row.values("hst-absent")...); err == nil {
					t.Fatalf("the %s was accepted for a host the inventory does not carry", row.name)
				}
				if n := count(t, db, "SELECT count(*) FROM "+row.table+" WHERE host_id = ?", "hst-absent"); n != 0 {
					t.Fatalf("%s rows for an absent host = %d, want 0", row.name, n)
				}
			}
		},
	},
	{
		Name: "one native snippet key is recorded once per host",
		Run: func(t *testing.T, db *store.DB) {
			seedCluster(t, db)
			seedHost(t, db, legacyHost, legacyHostName)
			seedHost(t, db, "hst-legacy-zk2", "zk2.example.test")

			insert := `INSERT INTO configuration_native_snippet (snippet_id, cluster_name, definition_id, definition_major, role, instance, host_id, snippet_key, layer, snippet_value, value_digest, actor)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
			values := func(hostID string, key string, value string) []any {
				return []any{newID(t, "snp"), schemaCluster, legacyDefinition, 1, legacyRole, legacyInstance, hostID, key, "native", value, legacyDigest, legacyConfirmation}
			}

			if err := exec(t, db, insert, values(legacyHost, "clientPort", "2181")...); err != nil {
				t.Fatalf("the snippet of the first host was rejected: %v", err)
			}
			if err := exec(t, db, insert, values("hst-legacy-zk2", "clientPort", "2182")...); err != nil {
				t.Fatalf("the same key on another host was rejected: %v", err)
			}
			if err := exec(t, db, insert, values(legacyHost, "clientPort", "2183")...); err == nil {
				t.Fatal("the same key was recorded twice for one host")
			}
			if n := count(t, db, "SELECT count(*) FROM configuration_native_snippet WHERE snippet_key = ?", "clientPort"); n != 2 {
				t.Fatalf("snippet rows = %d, want one per host", n)
			}
		},
	},
}

func TestSemanticContract(t *testing.T) {
	t.Parallel()

	runSemanticTable(t, semanticCases)
}

func runSemanticTable(t *testing.T, cases []seamCase) {
	t.Helper()

	for _, testCase := range cases {
		t.Run(testCase.Name, func(t *testing.T) {
			storetest.Both(t, func(t *testing.T, db *store.DB) {
				testCase.Run(t, db)
			})
		})
	}
}

func TestEmbeddedVersionParity(t *testing.T) {
	t.Parallel()

	postgres := store.SchemaMigrations(store.EnginePostgres)
	mysql := store.SchemaMigrations(store.EngineMySQL)

	if len(postgres) == 0 {
		t.Fatal("postgres embeds no migration")
	}
	if len(postgres) != len(mysql) {
		t.Fatalf("postgres embeds %d versions and mysql %d", len(postgres), len(mysql))
	}

	previous := ""
	for index, migration := range postgres {
		if len(migration.Version) != 4 {
			t.Fatalf("version %q is not four digits", migration.Version)
		}
		if previous != "" && migration.Version <= previous {
			t.Fatalf("version %s is not after %s", migration.Version, previous)
		}
		previous = migration.Version

		if migration.Version != mysql[index].Version || migration.Name != mysql[index].Name {
			t.Fatalf("postgres has %s %q against mysql %s %q", migration.Version, migration.Name, mysql[index].Version, mysql[index].Name)
		}
		if strings.TrimSpace(migration.SQL) == "" || strings.TrimSpace(mysql[index].SQL) == "" {
			t.Fatalf("version %s embeds no statement on one engine", migration.Version)
		}
	}
}

func TestMigrateAppliesEveryEmbeddedVersion(t *testing.T) {
	t.Parallel()

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		db := database.Open(t)
		if err := store.Migrate(context.Background(), db); err != nil {
			t.Fatalf("migrate %s: %v", database.Name, err)
		}

		migrations := store.SchemaMigrations(db.Engine())
		recorded := ledger(t, db)
		if len(recorded) != len(migrations) {
			t.Fatalf("ledger rows = %d, want %d", len(recorded), len(migrations))
		}
		for index, row := range recorded {
			if row.Version != migrations[index].Version {
				t.Fatalf("row %d version = %s, want %s", index, row.Version, migrations[index].Version)
			}
		}

		seed(t, db)
		if n := count(t, db, "SELECT count(*) FROM observation"); n != 0 {
			t.Fatalf("observations = %d, want 0", n)
		}
	})
}

func TestConcurrentMigrateOnAFreshDatabase(t *testing.T) {
	t.Parallel()

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		first := database.Open(t)
		second := database.Open(t)

		calls := []*store.DB{first, second}
		errs := make([]error, len(calls))
		var wait sync.WaitGroup
		for index, db := range calls {
			wait.Add(1)
			go func(index int, db *store.DB) {
				defer wait.Done()
				errs[index] = store.Migrate(context.Background(), db)
			}(index, db)
		}
		wait.Wait()

		for index, err := range errs {
			if err != nil {
				t.Fatalf("concurrent migrate call %d: %v", index, err)
			}
		}

		migrations := store.SchemaMigrations(first.Engine())
		recorded := ledger(t, first)
		if len(recorded) != len(migrations) {
			t.Fatalf("ledger rows = %d, want one per version (%d)", len(recorded), len(migrations))
		}
		for index, row := range recorded {
			if row.Version != migrations[index].Version {
				t.Fatalf("row %d version = %s, want %s", index, row.Version, migrations[index].Version)
			}
			if row.Engine != string(first.Engine()) {
				t.Fatalf("version %s engine = %s, want %s", row.Version, row.Engine, first.Engine())
			}
		}
	})
}
