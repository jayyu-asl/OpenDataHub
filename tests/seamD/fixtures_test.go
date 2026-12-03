package seamd_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	commandDigest  = "b4d9a7c3e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	evidenceDigest = "c5e0b8d4f6a718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90a1"
	planDigest     = "a3c8f6d2e4b50718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	planSnapshot   = `{"steps":[{"name":"restart","targets":["host-a/datanode"]}]}`
)

type seeded struct {
	Operation string
	Step      string
	Intent    string
	Attempt   string
}

type ledgerRow struct {
	Version   string
	Engine    string
	Checksum  string
	AppliedAt time.Time
}

func exec(t *testing.T, db *store.DB, query string, arguments ...any) error {
	t.Helper()

	_, err := db.SQL().ExecContext(context.Background(), db.Rebind(query), arguments...)
	return err
}

func mustExec(t *testing.T, db *store.DB, query string, arguments ...any) {
	t.Helper()

	if err := exec(t, db, query, arguments...); err != nil {
		t.Fatalf("execute %q: %v", query, err)
	}
}

func count(t *testing.T, db *store.DB, query string, arguments ...any) int {
	t.Helper()

	var rows int
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query), arguments...).Scan(&rows); err != nil {
		t.Fatalf("count with %q: %v", query, err)
	}
	return rows
}

func newID(t *testing.T, prefix string) string {
	t.Helper()

	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("draw an identifier: %v", err)
	}
	return prefix + "_" + hex.EncodeToString(suffix)
}

func insertOperation(t *testing.T, db *store.DB, operationID string, idempotencyKey string) error {
	t.Helper()

	return exec(t, db, "INSERT INTO operation (operation_id, idempotency_key, kind, scope, plan_digest, plan_snapshot, state, requested_by, controller_epoch) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		operationID, idempotencyKey, "restart", "cluster-a", planDigest, planSnapshot, "approved", "operator", 1)
}

func insertStep(t *testing.T, db *store.DB, stepID string, operationID string, ordinal int) error {
	t.Helper()

	return exec(t, db, "INSERT INTO operation_step (step_id, operation_id, ordinal, name, state, depends_on) VALUES (?, ?, ?, ?, ?, ?)",
		stepID, operationID, ordinal, "restart", "approved", "[]")
}

func insertIntent(t *testing.T, db *store.DB, intentID string, stepID string, targetRef string) error {
	t.Helper()

	return exec(t, db, "INSERT INTO target_intent (intent_id, step_id, target_ref, desired_state, success_probe, effect_class, state) VALUES (?, ?, ?, ?, ?, ?, ?)",
		intentID, stepID, targetRef, "running", "systemd-active", "observe_first", "not_run")
}

func insertAttempt(t *testing.T, db *store.DB, attemptID string, intentID string, fence int64) error {
	t.Helper()

	return exec(t, db, "INSERT INTO attempt (attempt_id, intent_id, fence, state, command_digest) VALUES (?, ?, ?, ?, ?)",
		attemptID, intentID, fence, "issued", commandDigest)
}

func insertObservation(t *testing.T, db *store.DB, observationID string, intentID string, attemptID any, satisfiesSuccess bool) error {
	t.Helper()

	return exec(t, db, "INSERT INTO observation (observation_id, intent_id, attempt_id, source, probe, observed_state, satisfies_success, evidence_digest) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		observationID, intentID, attemptID, "agent", "systemd-active", "active", satisfiesSuccess, evidenceDigest)
}

func seed(t *testing.T, db *store.DB) seeded {
	t.Helper()

	suffix := newID(t, "seed")
	rows := seeded{Operation: "op" + suffix, Step: "step" + suffix, Intent: "intent" + suffix, Attempt: "attempt" + suffix}

	if err := insertOperation(t, db, rows.Operation, "key"+suffix); err != nil {
		t.Fatalf("seed the operation: %v", err)
	}
	if err := insertStep(t, db, rows.Step, rows.Operation, 1); err != nil {
		t.Fatalf("seed the step: %v", err)
	}
	if err := insertIntent(t, db, rows.Intent, rows.Step, "host-a/datanode"); err != nil {
		t.Fatalf("seed the target intent: %v", err)
	}
	if err := insertAttempt(t, db, rows.Attempt, rows.Intent, 1); err != nil {
		t.Fatalf("seed the attempt: %v", err)
	}
	return rows
}

func ledger(t *testing.T, db *store.DB) []ledgerRow {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(), "SELECT version, engine, checksum, applied_at FROM schema_migration ORDER BY version")
	if err != nil {
		t.Fatalf("read the schema_migration ledger: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var recorded []ledgerRow
	for rows.Next() {
		var row ledgerRow
		if err := rows.Scan(&row.Version, &row.Engine, &row.Checksum, &row.AppliedAt); err != nil {
			t.Fatalf("read a schema_migration row: %v", err)
		}
		recorded = append(recorded, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the schema_migration ledger: %v", err)
	}
	return recorded
}

func ledgerSummary(rows []ledgerRow) []string {
	summary := make([]string, 0, len(rows))
	for _, row := range rows {
		summary = append(summary, strings.Join([]string{row.Version, row.Engine, row.Checksum, row.AppliedAt.UTC().Format(time.RFC3339Nano)}, " "))
	}
	return summary
}

func embeddedChecksum(t *testing.T, engine store.Engine, version string) string {
	t.Helper()

	checksum := ""
	for _, migration := range store.SchemaMigrations(engine) {
		if migration.Version != version {
			continue
		}
		digest := sha256Hex(migration.SQL)
		checksum = digest
	}
	if checksum == "" {
		t.Fatalf("%s has no embedded version %s", engine, version)
	}
	return checksum
}

func sha256Hex(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])
}
