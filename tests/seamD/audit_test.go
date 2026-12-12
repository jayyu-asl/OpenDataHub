package seamd_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

type chainEntry struct {
	Identifier int64
	PrevHash   string
	RowHash    string
}

func auditEvent() audit.Event {
	return audit.Event{
		Actor:           "operator@example",
		Effective:       "administrator@example",
		Scope:           "cluster-a",
		Action:          "operation.approve",
		ObjectType:      "operation",
		ObjectID:        "object_1",
		PrevState:       "approved",
		NewState:        "running",
		ControllerEpoch: 3,
		Detail:          map[string]any{"step": "restart"},
		CorrelationID:   "correlation_1",
	}
}

func appendEvent(t *testing.T, db *store.DB, event audit.Event) error {
	t.Helper()

	return db.WithTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return audit.Append(ctx, tx, db.Engine(), event)
	})
}

func appendAccepted(t *testing.T, db *store.DB, event audit.Event) {
	t.Helper()

	if err := appendEvent(t, db, event); err != nil {
		t.Fatalf("append the audit event: %v", err)
	}
}

func approveOperation(t *testing.T, db *store.DB, operationID string, event audit.Event) error {
	t.Helper()

	return audit.Critical(context.Background(), db, event, func(ctx context.Context, tx *sql.Tx) error {
		query := store.Bind(db.Engine(), "INSERT INTO operation (operation_id, idempotency_key, kind, scope, plan_digest, plan_snapshot, state, requested_by, controller_epoch) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)")
		_, err := tx.ExecContext(ctx, query, operationID, "key_"+operationID, "restart", "cluster-a", planDigest, planSnapshot, "approved", "operator", 1)
		return err
	})
}

func chain(t *testing.T, db *store.DB) []chainEntry {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(), "SELECT audit_id, prev_hash, row_hash FROM management_audit ORDER BY audit_id")
	if err != nil {
		t.Fatalf("read the chain: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var entries []chainEntry
	for rows.Next() {
		var entry chainEntry
		if err := rows.Scan(&entry.Identifier, &entry.PrevHash, &entry.RowHash); err != nil {
			t.Fatalf("read a chain row: %v", err)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the chain: %v", err)
	}
	return entries
}

func verifyChain(t *testing.T, db *store.DB) audit.Result {
	t.Helper()

	result, err := audit.Verify(context.Background(), db)
	if err != nil {
		t.Fatalf("verify the chain: %v", err)
	}
	return result
}

var auditCases = []seamCase{
	{
		Name: "a state change and its audit row commit together",
		Run: func(t *testing.T, db *store.DB) {
			event := auditEvent()
			operation := newID(t, "operation")
			event.ObjectID = operation

			if err := approveOperation(t, db, operation, event); err != nil {
				t.Fatalf("approve the operation: %v", err)
			}
			if n := count(t, db, "SELECT count(*) FROM operation WHERE operation_id = ?", operation); n != 1 {
				t.Fatalf("operation rows = %d, want 1", n)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit WHERE object_id = ?", operation); n != 1 {
				t.Fatalf("audit rows = %d, want 1", n)
			}

			result := verifyChain(t, db)
			if !result.Valid || result.Entries != 1 {
				t.Fatalf("result = %+v, want one valid entry", result)
			}
		},
	},
	{
		Name: "a critical effect is rolled back when its detail is refused",
		Run: func(t *testing.T, db *store.DB) {
			event := auditEvent()
			operation := newID(t, "operation")
			event.ObjectID = operation
			event.Detail = map[string]any{"note": "reset", "profile": map[string]any{"api_token": "leaked"}}

			err := approveOperation(t, db, operation, event)
			if !errors.Is(err, audit.ErrSecretDetail) {
				t.Fatalf("err = %v, want ErrSecretDetail", err)
			}
			if n := count(t, db, "SELECT count(*) FROM operation WHERE operation_id = ?", operation); n != 0 {
				t.Fatalf("operation rows = %d, want 0", n)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit"); n != 0 {
				t.Fatalf("audit rows = %d, want 0", n)
			}
		},
	},
	{
		Name: "a critical effect is rolled back when its audit row cannot be inserted",
		Run: func(t *testing.T, db *store.DB) {
			event := auditEvent()
			operation := newID(t, "operation")
			event.ObjectID = strings.Repeat("x", 65)

			err := approveOperation(t, db, operation, event)
			if err == nil {
				t.Fatal("the critical effect committed without its audit row")
			}
			if errors.Is(err, audit.ErrSecretDetail) {
				t.Fatalf("err = %v, want a database refusal", err)
			}
			if n := count(t, db, "SELECT count(*) FROM operation WHERE operation_id = ?", operation); n != 0 {
				t.Fatalf("operation rows = %d, want 0", n)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit"); n != 0 {
				t.Fatalf("audit rows = %d, want 0", n)
			}
		},
	},
	{
		Name: "an empty chain verifies and genesis carries an empty previous hash",
		Run: func(t *testing.T, db *store.DB) {
			empty := verifyChain(t, db)
			if !empty.Valid || empty.Entries != 0 || empty.FirstGap != nil {
				t.Fatalf("result = %+v, want a valid empty chain", empty)
			}

			appendAccepted(t, db, auditEvent())

			entries := chain(t, db)
			if len(entries) != 1 {
				t.Fatalf("entries = %d, want 1", len(entries))
			}
			if entries[0].PrevHash != "" {
				t.Fatalf("genesis prev_hash = %q, want the empty string", entries[0].PrevHash)
			}
			if len(entries[0].RowHash) != 64 {
				t.Fatalf("row_hash = %q, want 64 hex characters", entries[0].RowHash)
			}

			result := verifyChain(t, db)
			if !result.Valid || result.Entries != 1 || result.FirstGap != nil {
				t.Fatalf("result = %+v, want one valid entry", result)
			}
		},
	},
	{
		Name: "a deleted middle row is a gap at the next row's position",
		Run: func(t *testing.T, db *store.DB) {
			for range 3 {
				appendAccepted(t, db, auditEvent())
			}
			entries := chain(t, db)
			if len(entries) != 3 {
				t.Fatalf("entries = %d, want 3", len(entries))
			}

			mustExec(t, db, "DELETE FROM management_audit WHERE audit_id = ?", entries[1].Identifier)

			result := verifyChain(t, db)
			if result.Valid {
				t.Fatal("the chain verified after a row was removed")
			}
			if result.FirstGap == nil || result.FirstGap.Position != entries[2].Identifier {
				t.Fatalf("first gap = %+v, want position %d", result.FirstGap, entries[2].Identifier)
			}
			if result.FirstGap.Code != audit.CodePrevHashMismatch {
				t.Fatalf("code = %q, want %q", result.FirstGap.Code, audit.CodePrevHashMismatch)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit"); n != 2 {
				t.Fatalf("audit rows = %d, want 2: the chain was repaired", n)
			}
		},
	},
	{
		Name: "a modified detail is a row hash mismatch",
		Run: func(t *testing.T, db *store.DB) {
			for range 2 {
				appendAccepted(t, db, auditEvent())
			}
			entries := chain(t, db)

			mustExec(t, db, "UPDATE management_audit SET detail = ? WHERE audit_id = ?", `{"actor":"someone-else"}`, entries[0].Identifier)

			result := verifyChain(t, db)
			if result.Valid {
				t.Fatal("the chain verified after a detail was modified")
			}
			if result.FirstGap == nil || result.FirstGap.Position != entries[0].Identifier {
				t.Fatalf("first gap = %+v, want position %d", result.FirstGap, entries[0].Identifier)
			}
			if result.FirstGap.Code != audit.CodeRowHashMismatch {
				t.Fatalf("code = %q, want %q", result.FirstGap.Code, audit.CodeRowHashMismatch)
			}
		},
	},
	{
		Name: "a modified row hash is a row hash mismatch",
		Run: func(t *testing.T, db *store.DB) {
			appendAccepted(t, db, auditEvent())
			entries := chain(t, db)

			mustExec(t, db, "UPDATE management_audit SET row_hash = ? WHERE audit_id = ?", strings.Repeat("a", 64), entries[0].Identifier)

			result := verifyChain(t, db)
			if result.Valid {
				t.Fatal("the chain verified after a row hash was replaced")
			}
			if result.FirstGap == nil || result.FirstGap.Position != entries[0].Identifier {
				t.Fatalf("first gap = %+v, want position %d", result.FirstGap, entries[0].Identifier)
			}
			if result.FirstGap.Code != audit.CodeRowHashMismatch {
				t.Fatalf("code = %q, want %q", result.FirstGap.Code, audit.CodeRowHashMismatch)
			}
		},
	},
	{
		Name: "every stored column is covered by the row hash",
		Run: func(t *testing.T, db *store.DB) {
			event := auditEvent()
			appendAccepted(t, db, event)
			entry := chain(t, db)[0]

			var occurredAt time.Time
			var actor, action, objectType, objectID, prevState, newState, detail string
			var controllerEpoch int64
			query := store.Bind(db.Engine(), "SELECT actor, action, object_type, object_id, prev_state, new_state, controller_epoch, detail, occurred_at FROM management_audit WHERE audit_id = ?")
			if err := db.SQL().QueryRowContext(context.Background(), query, entry.Identifier).Scan(&actor, &action, &objectType, &objectID, &prevState, &newState, &controllerEpoch, &detail, &occurredAt); err != nil {
				t.Fatalf("read the audit row: %v", err)
			}

			tampers := []struct {
				column   string
				stored   any
				tampered any
			}{
				{column: "actor", stored: actor, tampered: "someone-else"},
				{column: "action", stored: action, tampered: "operation.reject"},
				{column: "object_type", stored: objectType, tampered: "cluster"},
				{column: "object_id", stored: objectID, tampered: "object_2"},
				{column: "prev_state", stored: prevState, tampered: "rejected"},
				{column: "new_state", stored: newState, tampered: "failed"},
				{column: "controller_epoch", stored: controllerEpoch, tampered: controllerEpoch + 1},
				{column: "detail", stored: detail, tampered: `{"effective":"someone-else"}`},
				{column: "occurred_at", stored: occurredAt, tampered: occurredAt.Add(time.Hour)},
			}
			for _, tamper := range tampers {
				mustExec(t, db, "UPDATE management_audit SET "+tamper.column+" = ? WHERE audit_id = ?", tamper.tampered, entry.Identifier)

				result := verifyChain(t, db)
				if result.Valid {
					t.Fatalf("the chain verified after %s was modified", tamper.column)
				}
				if result.FirstGap == nil || result.FirstGap.Position != entry.Identifier || result.FirstGap.Code != audit.CodeRowHashMismatch {
					t.Fatalf("%s: first gap = %+v, want position %d with %s", tamper.column, result.FirstGap, entry.Identifier, audit.CodeRowHashMismatch)
				}

				mustExec(t, db, "UPDATE management_audit SET "+tamper.column+" = ? WHERE audit_id = ?", tamper.stored, entry.Identifier)
				if result := verifyChain(t, db); !result.Valid {
					t.Fatalf("%s: the chain did not verify after the original value was restored", tamper.column)
				}
			}
		},
	},
	{
		Name: "a rolled back append is not a gap",
		Run: func(t *testing.T, db *store.DB) {
			appendAccepted(t, db, auditEvent())

			abandoned := errors.New("abandon the transaction")
			err := db.WithTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
				if err := audit.Append(ctx, tx, db.Engine(), auditEvent()); err != nil {
					return err
				}
				return abandoned
			})
			if !errors.Is(err, abandoned) {
				t.Fatalf("err = %v, want the abandoned marker", err)
			}

			appendAccepted(t, db, auditEvent())
			appendAccepted(t, db, auditEvent())

			entries := chain(t, db)
			if len(entries) != 3 {
				t.Fatalf("entries = %d, want 3", len(entries))
			}
			gapped := false
			for index := 1; index < len(entries); index++ {
				if entries[index].Identifier != entries[index-1].Identifier+1 {
					gapped = true
				}
			}
			if !gapped {
				t.Fatal("the identifiers are contiguous: the rollback consumed no identity")
			}

			result := verifyChain(t, db)
			if !result.Valid {
				t.Fatalf("result = %+v, want the identity gap to be accepted", result)
			}
		},
	},
	{
		Name: "a secret-like detail key is refused and nothing is written",
		Run: func(t *testing.T, db *store.DB) {
			details := []map[string]any{
				{"Password": "hunter2"},
				{"connection": map[string]any{"Passphrase": "opensesame"}},
				{"items": []any{map[string]any{"client_secret": "s"}}},
				{"privateKey": "pk"},
				{"credentials": "c"},
			}
			for index, detail := range details {
				event := auditEvent()
				event.Detail = detail
				err := appendEvent(t, db, event)
				if !errors.Is(err, audit.ErrSecretDetail) {
					t.Fatalf("detail %d: err = %v, want ErrSecretDetail", index, err)
				}
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit"); n != 0 {
				t.Fatalf("audit rows = %d, want 0", n)
			}

			plain := auditEvent()
			plain.Detail = map[string]any{"note": "the operator typed a password token into the note"}
			appendAccepted(t, db, plain)
		},
	},
	{
		Name: "an append into a finished transaction is refused",
		Run: func(t *testing.T, db *store.DB) {
			ctx := context.Background()
			tx, err := db.SQL().BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
			if err != nil {
				t.Fatalf("begin a transaction: %v", err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatalf("commit the transaction: %v", err)
			}

			if err := audit.Append(ctx, tx, db.Engine(), auditEvent()); err == nil {
				t.Fatal("the append was accepted into a finished transaction")
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit"); n != 0 {
				t.Fatalf("audit rows = %d, want 0", n)
			}
		},
	},
	{
		Name: "a concurrent append leaves one fork-free chain",
		Run: func(t *testing.T, db *store.DB) {
			const workers = 20
			const perWorker = 5

			ctx := context.Background()
			failures := make(chan error, workers*perWorker)
			var wait sync.WaitGroup
			for worker := range workers {
				wait.Add(1)
				go func(worker int) {
					defer wait.Done()
					for index := range perWorker {
						event := auditEvent()
						event.Actor = fmt.Sprintf("worker-%d", worker)
						event.Detail = map[string]any{"worker": worker, "index": index}
						err := store.RetryDeadlock(ctx, 8, func() error {
							return appendEvent(t, db, event)
						})
						if err != nil {
							failures <- fmt.Errorf("worker %d append %d: %w", worker, index, err)
							return
						}
					}
				}(worker)
			}
			wait.Wait()
			close(failures)
			for err := range failures {
				t.Fatalf("concurrent append: %v", err)
			}

			result := verifyChain(t, db)
			if !result.Valid || result.Entries != workers*perWorker {
				t.Fatalf("result = %+v, want %d valid entries", result, workers*perWorker)
			}
			if n := count(t, db, "SELECT count(DISTINCT prev_hash) FROM management_audit"); n != workers*perWorker {
				t.Fatalf("distinct previous hashes = %d, want %d", n, workers*perWorker)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit WHERE prev_hash = ?", ""); n != 1 {
				t.Fatalf("genesis rows = %d, want 1", n)
			}
		},
	},
	{
		Name: "the audit detail names identity scope and correlation",
		Run: func(t *testing.T, db *store.DB) {
			event := auditEvent()
			event.CorrelationID = "correlation_" + newID(t, "call")
			appendAccepted(t, db, event)

			var detail string
			var occurredAt time.Time
			var actor, action, objectType, objectID, newState string
			var epoch int64
			query := store.Bind(db.Engine(), "SELECT actor, action, object_type, object_id, new_state, controller_epoch, detail, occurred_at FROM management_audit WHERE object_id = ?")
			if err := db.SQL().QueryRowContext(context.Background(), query, event.ObjectID).Scan(&actor, &action, &objectType, &objectID, &newState, &epoch, &detail, &occurredAt); err != nil {
				t.Fatalf("read the audit row: %v", err)
			}

			if actor != event.Actor || action != event.Action || objectType != event.ObjectType || objectID != event.ObjectID {
				t.Fatalf("attribution = %s %s %s %s", actor, action, objectType, objectID)
			}
			if newState != event.NewState || epoch != event.ControllerEpoch {
				t.Fatalf("state = %s epoch %d", newState, epoch)
			}
			now, err := db.Now(context.Background())
			if err != nil {
				t.Fatalf("read the database clock: %v", err)
			}
			if delta := now.Sub(occurredAt.UTC()); delta > time.Minute || delta < -time.Minute {
				t.Fatalf("occurred_at is %s away from the database clock", delta)
			}

			var fields map[string]any
			if err := json.Unmarshal([]byte(detail), &fields); err != nil {
				t.Fatalf("detail %q is not JSON: %v", detail, err)
			}
			if fields["effective"] != event.Effective {
				t.Fatalf("effective = %v, want %s", fields["effective"], event.Effective)
			}
			if fields["scope"] != event.Scope {
				t.Fatalf("scope = %v, want %s", fields["scope"], event.Scope)
			}
			if fields["correlation_id"] != event.CorrelationID {
				t.Fatalf("correlation_id = %v, want %s", fields["correlation_id"], event.CorrelationID)
			}
			if fields["step"] != "restart" {
				t.Fatalf("step = %v, want restart", fields["step"])
			}
			for key := range fields {
				lowered := strings.ToLower(key)
				for _, term := range []string{"password", "secret", "token", "credential", "passphrase", "privatekey"} {
					if strings.Contains(lowered, term) {
						t.Fatalf("detail carries the secret-like key %q", key)
					}
				}
			}
		},
	},
}

func TestAuditContract(t *testing.T) {
	t.Parallel()

	runSemanticTable(t, auditCases)
}
