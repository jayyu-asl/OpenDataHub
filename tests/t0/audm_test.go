package t0_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func runAUDM(t *testing.T) {
	clearRecord(t, t0CaseAUDM)

	observed := make([]string, 0, 12)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db, "")
		f.take(t)
		f.bootstrap(t)
		token := f.createToken(t, f.client, f.signIn(t, f.client, t0Actor, t0Password))

		issued := f.seedWork(t, "agent-aud-m-inflight", t0HostName, "aud-m-inflight")
		operationID := operationOfIntent(t, db, issued.IntentID)
		audited := count(t, db, "SELECT count(*) FROM management_audit")

		withholdDurableAudit(t, db)

		status, body := f.do(t, f.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/operations", operationBody("aud-m-refused"), bearerHeader(token))
		if status == http.StatusCreated || status == http.StatusOK {
			t.Fatalf("the critical effect was admitted without durable audit: %d (%s)", status, body)
		}
		if n := count(t, db, "SELECT count(*) FROM operation WHERE idempotency_key = ?", "aud-m-refused"); n != 0 {
			t.Fatalf("the refused submission wrote %d operations, want none", n)
		}
		if n := count(t, db, "SELECT count(*) FROM operation"); n != 1 {
			t.Fatalf("operations = %d, want the single operation that asked for the in-flight work", n)
		}
		if n := count(t, db, "SELECT count(*) FROM target_intent"); n != 1 {
			t.Fatalf("target intents = %d, want no intent of the refused submission", n)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit_withheld"); n != audited {
			t.Fatalf("audit rows = %d while the audit store is withheld, want the %d rows of the earlier effects and no partial row", n, audited)
		}

		state, fence, holder := intentRecord(t, db, issued.IntentID)
		if state != attempt.IntentExecuting || fence != issued.Fence || holder != "agent-aud-m-inflight" {
			t.Fatalf("in-flight work = %s at fence %d held by %q, want the recorded disposition", state, fence, holder)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt WHERE intent_id = ? AND state = ?", issued.IntentID, attempt.AttemptIssued); n != 1 {
			t.Fatalf("the in-flight attempt is not recorded as issued")
		}
		if n := count(t, db, "SELECT count(*) FROM target_intent WHERE intent_id = ? AND lease_expires_at IS NOT NULL", issued.IntentID); n != 1 {
			t.Fatalf("the in-flight work carries no lease, so its stale ownership cannot be read")
		}

		status, body = f.do(t, f.client, http.MethodGet, "/api/v1/clusters/"+t0Cluster+"/operations/"+operationID, nil, bearerHeader(token))
		if status != http.StatusOK {
			t.Fatalf("reading the in-flight operation with the audit store withheld = %d (%s)", status, body)
		}
		if state, _, _ := intentRecord(t, db, issued.IntentID); state != attempt.IntentExecuting {
			t.Fatalf("the in-flight work moved to %s while the audit store was withheld", state)
		}

		restoreDurableAudit(t, db)

		status, body = f.do(t, f.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/operations", operationBody("aud-m-refused"), bearerHeader(token))
		if status != http.StatusCreated {
			t.Fatalf("the same effect once audit is writable = %d (%s)", status, body)
		}
		recorded := operationIDOf(t, body)
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND object_id = ?", "operation_submit", recorded); n != 1 {
			t.Fatalf("audit rows for the admitted effect = %d, want the attributable row", n)
		}
		if state, fenceAfter, _ := intentRecord(t, db, issued.IntentID); state != attempt.IntentExecuting || fenceAfter != fence {
			t.Fatalf("the in-flight work moved to %s at fence %d across the refusal", state, fenceAfter)
		}
		verified, err := audit.Verify(context.Background(), db)
		if err != nil || !verified.Valid {
			t.Fatalf("the audit chain after the refusal = %+v (%v)", verified, err)
		}

		observed = append(observed,
			string(db.Engine())+": with the durable audit store withheld the submission was refused to the caller and wrote no operation, step or intent",
			string(db.Engine())+": the in-flight work kept its disposition "+state+" at fence "+itoa(fence)+" held by "+holder+" with its attempt issued and its lease recorded",
			string(db.Engine())+": reads kept serving the in-flight operation while the refusal was raised, so the refusal was not console-only",
			string(db.Engine())+": the same effect was admitted and attributed once the audit store was writable, and the chain verified",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CaseAUDM,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI, one management database process per engine",
		FaultClass:         faultInGuest,
		Engines:            "postgres, mysql",
		WhatItProves:       "A critical management effect is refused to its caller before any native effect when its durable attributable audit row cannot be written, no operation, step or intent is written, the in-flight work keeps a readable disposition with its holder, fence and lease, and the same effect is admitted and attributed once durable audit is writable.",
		WhatItDoesNotProve: "The accepted estate audit buffer under load: no buffer-limit exhaustion, no sustained write failure at a declared limit, no EL9 guest, no native data-plane audit sink and no claim that the console message alone gates an effect.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/AUD-M ./tests/t0",
		Observed:           observed,
	})
}

func withholdDurableAudit(t *testing.T, db *store.DB) {
	t.Helper()

	execute(t, db, "ALTER TABLE management_audit RENAME TO management_audit_withheld")
}

func restoreDurableAudit(t *testing.T, db *store.DB) {
	t.Helper()

	execute(t, db, "ALTER TABLE management_audit_withheld RENAME TO management_audit")
}

func operationOfIntent(t *testing.T, db *store.DB, intentID string) string {
	t.Helper()

	var operationID string
	query := db.Rebind("SELECT s.operation_id FROM target_intent i JOIN operation_step s ON s.step_id = i.step_id WHERE i.intent_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, intentID).Scan(&operationID); err != nil {
		t.Fatalf("read the operation of intent %s: %v", intentID, err)
	}
	return operationID
}
