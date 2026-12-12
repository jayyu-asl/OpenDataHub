package seamd_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/epoch"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	matrixCluster  = "cluster-a"
	matrixHost     = "node-a.example.test"
	matrixAgentOne = "agent-one"
	matrixAgentTwo = "agent-two"
	matrixActor    = "administrator@example"
	matrixPassword = "correct horse battery staple"

	interruptedVersion = "0925"
	interruptedTable   = "agent_watermark"

	deadlockBudget = 5
	deadlockLimit  = 60 * time.Second
)

type holdingEpoch struct{ value int64 }

func (e holdingEpoch) Holds() bool { return true }

func (e holdingEpoch) Value() int64 { return e.value }

type stubAuthorizer struct{}

func (stubAuthorizer) Authorize(context.Context, *http.Request, api.Operation) (api.Principal, error) {
	return api.Principal{
		Identity:  matrixActor,
		Effective: matrixActor,
		Method:    "bearer",
		Scope:     matrixCluster,
		Grants:    []api.Grant{{Scope: "*", Verb: "*", Object: "*"}},
	}, nil
}

var matrixCases = []seamCase{
	{
		Name: "two workers claim one target intent and only one holds it",
		Run: func(t *testing.T, db *store.DB) {
			attempts := matrixAttempts(t, db)
			operations := matrixOperations(t, db, attempts)
			submission := matrixSubmission(t, operations, "matrix-claim")

			type claimResult struct {
				agentID string
				claimed attempt.Claimed
				err     error
			}
			results := make(chan claimResult, 2)
			var wait sync.WaitGroup
			start := make(chan struct{})
			for _, agentID := range []string{matrixAgentOne, matrixAgentTwo} {
				wait.Add(1)
				go func(agentID string) {
					defer wait.Done()
					<-start
					result, err := attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: agentID, Host: matrixHost})
					results <- claimResult{agentID: agentID, claimed: result, err: err}
				}(agentID)
			}
			close(start)
			wait.Wait()
			close(results)

			winners := make([]claimResult, 0, 2)
			losers := make([]claimResult, 0, 2)
			for result := range results {
				if result.err != nil {
					t.Fatalf("a concurrent claim failed: %v", result.err)
				}
				if result.claimed.HasWork {
					winners = append(winners, result)
					continue
				}
				losers = append(losers, result)
			}
			if len(winners) != 1 || len(losers) != 1 {
				t.Fatalf("winners = %d and losers = %d, want exactly one of each", len(winners), len(losers))
			}

			winner := winners[0]
			loser := losers[0]
			if owner := intentOperation(t, db, winner.claimed.IntentID); owner != submission.ID {
				t.Fatalf("the winning claim holds an intent of %s, want %s", owner, submission.ID)
			}
			holder, fence := intentHolder(t, db, winner.claimed.IntentID)
			if holder != winner.agentID {
				t.Fatalf("holder = %q, want the winning worker %q", holder, winner.agentID)
			}
			if fence != 1 || winner.claimed.Fence != 1 {
				t.Fatalf("fence = %d and claimed fence = %d, want 1", fence, winner.claimed.Fence)
			}

			if stolen := conditionalClaim(t, db, winner.claimed.IntentID, loser.agentID); stolen != 0 {
				t.Fatalf("the loser's conditional claim updated %d rows, want 0", stolen)
			}
			renewal, err := attempts.RenewLease(context.Background(), loser.agentID, winner.claimed.AttemptID, winner.claimed.Fence)
			if err != nil {
				t.Fatalf("the loser renewed the lease: %v", err)
			}
			if renewal.Accepted || renewal.Reason != attempt.ReasonAuthorityLost {
				t.Fatalf("renewal by the loser = %+v, want %s", renewal, attempt.ReasonAuthorityLost)
			}
			if again, _ := intentHolder(t, db, winner.claimed.IntentID); again != winner.agentID {
				t.Fatalf("holder = %q after the loser's claim, want %q", again, winner.agentID)
			}
			if n := count(t, db, "SELECT count(*) FROM attempt WHERE intent_id = ?", winner.claimed.IntentID); n != 1 {
				t.Fatalf("attempts of the claimed intent = %d, want the single issued attempt", n)
			}
		},
	},
	{
		Name: "an expired lease is taken over and a late result changes no outcome",
		Run: func(t *testing.T, db *store.DB) {
			attempts := matrixAttempts(t, db)
			operations := matrixOperations(t, db, attempts)
			matrixSubmission(t, operations, "matrix-takeover")

			first := claimFor(t, attempts, matrixAgentOne)
			if !first.HasWork {
				t.Fatal("the first claim received no work")
			}
			expireLease(t, db, first.IntentID)

			second, err := attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: matrixAgentTwo, Host: matrixHost})
			if err != nil {
				t.Fatalf("claim after the lease expired: %v", err)
			}
			if !second.HasWork || second.IntentID != first.IntentID {
				t.Fatalf("the takeover claim = %+v, want the same intent %s", second, first.IntentID)
			}
			if second.Fence != first.Fence+1 {
				t.Fatalf("takeover fence = %d, want %d", second.Fence, first.Fence+1)
			}

			late, err := attempts.Result(context.Background(), attempt.ResultInput{
				AgentID:       matrixAgentOne,
				AttemptID:     first.AttemptID,
				Fence:         first.Fence,
				Outcome:       effect.OutcomeObserved,
				Probe:         operation.ProbeUnitActive,
				ObservedState: effect.StateActive,
			})
			if err != nil {
				t.Fatalf("the late result was not stored: %v", err)
			}
			if !late.Accepted || late.Reason != attempt.ReasonStaleFence {
				t.Fatalf("late result = %+v, want an accepted %s", late, attempt.ReasonStaleFence)
			}

			state, fence := intentState(t, db, first.IntentID)
			if fence != second.Fence || state == attempt.IntentCompleted {
				t.Fatalf("intent = %s at fence %d, want it open at fence %d after the late result", state, fence, second.Fence)
			}
			if n := count(t, db, "SELECT count(*) FROM observation WHERE attempt_id = ? AND terminal = TRUE", first.AttemptID); n != 0 {
				t.Fatalf("terminal observations of the superseded attempt = %d, want 0", n)
			}
			if n := count(t, db, "SELECT count(*) FROM observation WHERE attempt_id = ?", first.AttemptID); n != 1 {
				t.Fatalf("stored observations of the superseded attempt = %d, want 1", n)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "stale_result"); n != 1 {
				t.Fatalf("stale_result audit rows = %d, want 1", n)
			}
			if n := count(t, db, "SELECT count(*) FROM attempt WHERE intent_id = ? AND state = ? AND fence = ?", first.IntentID, attempt.AttemptAbandoned, first.Fence); n != 1 {
				t.Fatalf("the superseded attempt is not recorded as abandoned: %d rows", n)
			}

			current, err := attempts.Result(context.Background(), attempt.ResultInput{
				AgentID:       matrixAgentTwo,
				AttemptID:     second.AttemptID,
				Fence:         second.Fence,
				Outcome:       effect.OutcomeObserved,
				Probe:         operation.ProbeUnitActive,
				ObservedState: effect.StateActive,
			})
			if err != nil {
				t.Fatalf("the current holder reported its result: %v", err)
			}
			if !current.Accepted || current.Reason != attempt.IntentCompleted {
				t.Fatalf("current result = %+v, want %s", current, attempt.IntentCompleted)
			}
			if state, _ := intentState(t, db, first.IntentID); state != attempt.IntentCompleted {
				t.Fatalf("intent = %s after the current result, want completed", state)
			}
		},
	},
	{
		Name: "an ambiguous commit resolves to the existing operation",
		Run: func(t *testing.T, db *store.DB) {
			server := matrixOperationServer(t, db)
			key := "matrix-ambiguous"
			status, body := postJSON(t, server, clusterSubmitPath(), matrixBody(key, "running"))
			if status != http.StatusCreated {
				t.Fatalf("the first submit = %d (%s)", status, body)
			}
			first := submitResponse(t, body)
			if first.Replayed {
				t.Fatal("the first submit is reported as a replay")
			}

			status, body = postJSON(t, server, clusterSubmitPath(), matrixBody(key, "running"))
			if status != http.StatusCreated {
				t.Fatalf("the repeated submit = %d (%s)", status, body)
			}
			second := submitResponse(t, body)
			if !second.Replayed {
				t.Fatal("the repeated submit is not reported as a replay")
			}
			if second.OperationID != first.OperationID {
				t.Fatalf("operation ids = %s then %s, want the recorded operation", first.OperationID, second.OperationID)
			}

			if n := count(t, db, "SELECT count(*) FROM operation WHERE idempotency_key = ?", key); n != 1 {
				t.Fatalf("operations = %d, want the single recorded operation", n)
			}
			if n := count(t, db, "SELECT count(*) FROM operation_step s JOIN operation o ON o.operation_id = s.operation_id WHERE o.idempotency_key = ?", key); n != 1 {
				t.Fatalf("operation steps = %d, want 1", n)
			}
			if n := count(t, db, "SELECT count(*) FROM target_intent i JOIN operation_step s ON s.step_id = i.step_id JOIN operation o ON o.operation_id = s.operation_id WHERE o.idempotency_key = ?", key); n != 1 {
				t.Fatalf("target intents = %d, want 1", n)
			}
			if n := count(t, db, "SELECT count(*) FROM attempt"); n != 0 {
				t.Fatalf("attempts = %d, want none for an approved intent", n)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND object_id = ?", "operation_submit", first.OperationID); n != 1 {
				t.Fatalf("operation_submit audits = %d, want 1", n)
			}
		},
	},
	{
		Name: "a real deadlock is retried within the bound and a non-deadlock error is not retried",
		Run: func(t *testing.T, db *store.DB) {
			left := newID(t, "op")
			right := newID(t, "op")
			if err := insertOperation(t, db, left, newID(t, "key")); err != nil {
				t.Fatalf("seed the left operation: %v", err)
			}
			if err := insertOperation(t, db, right, newID(t, "key")); err != nil {
				t.Fatalf("seed the right operation: %v", err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), deadlockLimit)
			defer cancel()

			var leftCalls, rightCalls int64
			var deadlocks int64
			leftHeld := make(chan struct{})
			rightHeld := make(chan struct{})
			var signalLeft, signalRight sync.Once

			update := db.Rebind("UPDATE operation SET state = ? WHERE operation_id = ?")
			leftFirst := func() error {
				atomic.AddInt64(&leftCalls, 1)
				err := db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
					if _, err := tx.ExecContext(ctx, update, operation.StateRunning, left); err != nil {
						return err
					}
					signalLeft.Do(func() { close(leftHeld) })
					<-rightHeld
					_, err := tx.ExecContext(ctx, update, operation.StateRunning, right)
					return err
				})
				if store.IsDeadlock(err) {
					atomic.AddInt64(&deadlocks, 1)
				}
				return err
			}
			rightFirst := func() error {
				atomic.AddInt64(&rightCalls, 1)
				err := db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
					if _, err := tx.ExecContext(ctx, update, operation.StateRunning, right); err != nil {
						return err
					}
					signalRight.Do(func() { close(rightHeld) })
					<-leftHeld
					_, err := tx.ExecContext(ctx, update, operation.StateRunning, left)
					return err
				})
				if store.IsDeadlock(err) {
					atomic.AddInt64(&deadlocks, 1)
				}
				return err
			}

			failures := make(chan error, 2)
			var wait sync.WaitGroup
			wait.Add(2)
			go func() {
				defer wait.Done()
				if err := store.RetryDeadlock(ctx, deadlockBudget, leftFirst); err != nil {
					failures <- err
				}
			}()
			go func() {
				defer wait.Done()
				if err := store.RetryDeadlock(ctx, deadlockBudget, rightFirst); err != nil {
					failures <- err
				}
			}()
			wait.Wait()
			close(failures)
			for err := range failures {
				t.Fatalf("the deadlocking transactions did not recover: %v", err)
			}

			if deadlocks < 1 {
				t.Fatalf("deadlock errors = %d, want the engine to report a deadlock", deadlocks)
			}
			if leftCalls > deadlockBudget || rightCalls > deadlockBudget {
				t.Fatalf("retry calls = %d and %d, want at most %d", leftCalls, rightCalls, deadlockBudget)
			}
			if total := leftCalls + rightCalls; total < 3 {
				t.Fatalf("retry calls = %d, want the deadlock victim to be retried", total)
			}
			if n := count(t, db, "SELECT count(*) FROM operation WHERE operation_id IN (?, ?) AND state = ?", left, right, operation.StateRunning); n != 2 {
				t.Fatalf("committed operations = %d, want both", n)
			}

			refusals := 0
			notDeadlock := errors.New("matrix: the operation is refused")
			err := store.RetryDeadlock(ctx, deadlockBudget, func() error {
				refusals++
				return notDeadlock
			})
			if !errors.Is(err, notDeadlock) {
				t.Fatalf("err = %v, want the original refusal", err)
			}
			if refusals != 1 {
				t.Fatalf("refusal calls = %d, want a non-deadlock error to be tried once", refusals)
			}

			duplicateKey := newID(t, "key")
			if err := insertOperation(t, db, newID(t, "op"), duplicateKey); err != nil {
				t.Fatalf("seed the duplicate idempotency key: %v", err)
			}
			duplicates := 0
			err = store.RetryDeadlock(ctx, deadlockBudget, func() error {
				duplicates++
				return insertOperation(t, db, newID(t, "op"), duplicateKey)
			})
			if !store.IsDuplicateKey(err) {
				t.Fatalf("err = %v, want the duplicate key error", err)
			}
			if duplicates != 1 {
				t.Fatalf("duplicate calls = %d, want a duplicate key to be tried once", duplicates)
			}
		},
	},
	{
		Name: "a partially applied migration is completed and a bad ledger refuses before executing",
		Run: func(t *testing.T, db *store.DB) {
			statement := embeddedStatement(t, db.Engine(), interruptedVersion)
			dropInterrupted(t, db)

			mustExec(t, db, statement)
			if n := count(t, db, "SELECT count(*) FROM schema_migration WHERE version = ?", interruptedVersion); n != 0 {
				t.Fatalf("ledger rows for %s = %d, want none before the restart", interruptedVersion, n)
			}

			if err := store.Migrate(context.Background(), db); err != nil {
				t.Fatalf("the restart did not complete the interrupted migration: %v", err)
			}
			recorded := ledger(t, db)
			found := false
			for _, row := range recorded {
				if row.Version != interruptedVersion {
					continue
				}
				found = true
				if row.Checksum != embeddedChecksum(t, db.Engine(), interruptedVersion) {
					t.Fatalf("checksum = %s, want the embedded checksum", row.Checksum)
				}
				now, err := db.Now(context.Background())
				if err != nil {
					t.Fatalf("read the database clock: %v", err)
				}
				if delta := now.Sub(row.AppliedAt.UTC()); delta > time.Minute || delta < -time.Minute {
					t.Fatalf("applied_at is %s away from the database clock", delta)
				}
			}
			if !found {
				t.Fatalf("version %s was not recorded after the restart", interruptedVersion)
			}
			if n := count(t, db, "SELECT count(*) FROM "+interruptedTable); n != 0 {
				t.Fatalf("rows in %s = %d, want an empty table", interruptedTable, n)
			}

			before := ledgerSummary(ledger(t, db))
			if err := store.Migrate(context.Background(), db); err != nil {
				t.Fatalf("the second restart: %v", err)
			}
			after := ledgerSummary(ledger(t, db))
			if strings.Join(before, "\n") != strings.Join(after, "\n") {
				t.Fatalf("the second restart moved the ledger:\n%s", strings.Join(after, "\n"))
			}

			dropInterrupted(t, db)
			mustExec(t, db, "UPDATE schema_migration SET checksum = ? WHERE version = ?", strings.Repeat("d", 64), "0001")
			err := store.Migrate(context.Background(), db)
			if !errors.Is(err, store.ErrSchemaChecksum) {
				t.Fatalf("err = %v, want ErrSchemaChecksum", err)
			}
			if n := count(t, db, "SELECT count(*) FROM schema_migration WHERE version = ?", interruptedVersion); n != 0 {
				t.Fatalf("version %s was recorded after a refused migration", interruptedVersion)
			}
			if tableExists(t, db, interruptedTable) {
				t.Fatalf("%s exists: the refused migration executed a statement", interruptedTable)
			}

			mustExec(t, db, "UPDATE schema_migration SET checksum = ? WHERE version = ?", embeddedChecksum(t, db.Engine(), "0001"), "0001")
			mustExec(t, db, "INSERT INTO schema_migration (version, engine, checksum) VALUES (?, ?, ?)", "0009", string(db.Engine()), strings.Repeat("e", 64))
			err = store.Migrate(context.Background(), db)
			if !errors.Is(err, store.ErrSchemaVersionUnknown) {
				t.Fatalf("err = %v, want ErrSchemaVersionUnknown", err)
			}
			if tableExists(t, db, interruptedTable) {
				t.Fatalf("%s exists: the refused migration executed a statement", interruptedTable)
			}
		},
	},
	{
		Name: "a non-UTC session leaves the lease instant and the ownership decision unchanged",
		Run: func(t *testing.T, db *store.DB) {
			attempts := matrixAttempts(t, db)
			operations := matrixOperations(t, db, attempts)
			matrixSubmission(t, operations, "matrix-time-zone")
			claimed := claimFor(t, attempts, matrixAgentOne)
			if !claimed.HasWork {
				t.Fatal("the claim received no work")
			}

			shifted := shiftedSession(t, db)
			if offset := sessionOffsetSeconds(t, db.Engine(), shifted); offset != 8*60*60 {
				t.Fatalf("the shifted session offset = %d, want eight hours", offset)
			}
			if offset := sessionOffsetSeconds(t, db.Engine(), db.SQL()); offset != 0 {
				t.Fatalf("the application session offset = %d, want the UTC session", offset)
			}

			appExpiry := readLeaseExpiry(t, db.Engine(), db.SQL(), claimed.IntentID)
			shiftedExpiry := readLeaseExpiry(t, db.Engine(), shifted, claimed.IntentID)
			if !appExpiry.Equal(shiftedExpiry) {
				t.Fatalf("expiry = %s through the application session and %s through the shifted session", appExpiry, shiftedExpiry)
			}
			now, err := db.Now(context.Background())
			if err != nil {
				t.Fatalf("read the database clock: %v", err)
			}
			if delta := now.Sub(time.Now().UTC()); delta > time.Minute || delta < -time.Minute {
				t.Fatalf("the database clock is %s away from UTC", delta)
			}

			live := leaseLive(t, db.Engine(), db.SQL(), claimed.IntentID)
			renewal, err := attempts.RenewLease(context.Background(), matrixAgentOne, claimed.AttemptID, claimed.Fence)
			if err != nil {
				t.Fatalf("renew the lease: %v", err)
			}
			if renewal.Accepted != (live == 1) {
				t.Fatalf("the lease is live = %v in the database and the renewal = %+v", live == 1, renewal)
			}

			exec(t, db, "UPDATE target_intent SET lease_expires_at = ? WHERE intent_id = ?", now.Add(-time.Minute), claimed.IntentID)
			if !readLeaseExpiry(t, db.Engine(), db.SQL(), claimed.IntentID).Equal(readLeaseExpiry(t, db.Engine(), shifted, claimed.IntentID)) {
				t.Fatal("the shifted session reads a different expiry after the lease moved into the past")
			}
			if leaseLive(t, db.Engine(), db.SQL(), claimed.IntentID) != 0 {
				t.Fatal("the lease is still live in the database clock")
			}

			takeover, err := attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: matrixAgentTwo, Host: matrixHost})
			if err != nil {
				t.Fatalf("claim after the lease expired: %v", err)
			}
			if !takeover.HasWork || takeover.Fence != claimed.Fence+1 {
				t.Fatalf("takeover = %+v, want the intent at fence %d", takeover, claimed.Fence+1)
			}
		},
	},
	{
		Name: "a repeated idempotency key with a different payload is a conflict and writes no second operation",
		Run: func(t *testing.T, db *store.DB) {
			server := matrixOperationServer(t, db)
			key := "matrix-mismatch"
			status, body := postJSON(t, server, clusterSubmitPath(), matrixBody(key, "running"))
			if status != http.StatusCreated {
				t.Fatalf("the first submit = %d (%s)", status, body)
			}
			recorded := submitResponse(t, body)

			status, body = postJSON(t, server, clusterSubmitPath(), matrixBody(key, "stopped"))
			if status != http.StatusConflict {
				t.Fatalf("the different payload = %d (%s), want 409", status, body)
			}
			code, params := errorEnvelope(t, body)
			if code != api.CodeConflict {
				t.Fatalf("code = %q, want %q", code, api.CodeConflict)
			}
			if params["reason"] != operation.ReasonIdempotencyMismatch {
				t.Fatalf("reason = %v, want %s", params["reason"], operation.ReasonIdempotencyMismatch)
			}

			if n := count(t, db, "SELECT count(*) FROM operation WHERE idempotency_key = ?", key); n != 1 {
				t.Fatalf("operations = %d, want the single recorded operation", n)
			}
			if n := count(t, db, "SELECT count(*) FROM operation WHERE operation_id <> ?", recorded.OperationID); n != 0 {
				t.Fatalf("other operations = %d, want none", n)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "operation_submit"); n != 1 {
				t.Fatalf("operation_submit audits = %d, want 1", n)
			}
			if n := count(t, db, "SELECT count(*) FROM target_intent WHERE desired_state = ?", "stopped"); n != 0 {
				t.Fatalf("intents of the refused payload = %d, want none", n)
			}
		},
	},
	{
		Name: "a second manager serves reads and refuses a mutating route while the epoch is held",
		Run: func(t *testing.T, db *store.DB) {
			activeEpoch := newEpoch(t, db)
			standbyEpoch := newEpoch(t, db)
			active := newManagerFixture(t, db, activeEpoch)
			standby := newManagerFixture(t, db, standbyEpoch)

			taken, err := activeEpoch.Take(context.Background())
			if err != nil {
				t.Fatalf("the active manager took the epoch: %v", err)
			}
			if taken.Role != epoch.RoleActive {
				t.Fatalf("the active manager role = %s, want %s", taken.Role, epoch.RoleActive)
			}
			held := taken.Epoch

			standbyTaken, err := standbyEpoch.Take(context.Background())
			if err != nil {
				t.Fatalf("the second manager took the epoch: %v", err)
			}
			if standbyTaken.Role != epoch.RoleStandby {
				t.Fatalf("the second manager role = %s, want %s", standbyTaken.Role, epoch.RoleStandby)
			}
			if standbyTaken.Epoch != held {
				t.Fatalf("epoch = %d after the second take, want %d", standbyTaken.Epoch, held)
			}
			if n := count(t, db, "SELECT count(*) FROM controller_epoch"); n != 1 {
				t.Fatalf("controller_epoch rows = %d, want 1", n)
			}

			bootstrapAdministrator(t, active)
			csrf := signIn(t, active)
			token := createToken(t, active, csrf)

			status, body := standby.do(t, http.MethodGet, "/api/v1/tokens", nil, bearerHeader(token))
			if status != http.StatusOK {
				t.Fatalf("the standby read = %d (%s), want the read to be served", status, body)
			}

			status, body = standby.do(t, http.MethodPost, "/api/v1/clusters", map[string]string{"name": matrixCluster}, bearerHeader(token))
			if status != http.StatusForbidden {
				t.Fatalf("the standby mutation = %d (%s), want 403", status, body)
			}
			code, params := errorEnvelope(t, body)
			if code != api.CodeForbidden || params["reason"] != "epoch_not_held" {
				t.Fatalf("standby refusal = %s/%v, want forbidden with epoch_not_held (%s)", code, params, body)
			}
			if n := count(t, db, "SELECT count(*) FROM cluster"); n != 0 {
				t.Fatalf("clusters = %d, want none written by the standby", n)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND detail LIKE ?", "deny", "%epoch_not_held%"); n != 1 {
				t.Fatalf("audited epoch denials = %d, want the standby refusal to be audited", n)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND detail LIKE ?", "epoch_takeover", "%"+standbyEpoch.Holder()+"%"); n != 0 {
				t.Fatalf("epoch takeovers by the standby = %d, want none", n)
			}

			status, body = active.do(t, http.MethodPost, "/api/v1/clusters", map[string]string{"name": matrixCluster}, bearerHeader(token))
			if status != http.StatusCreated {
				t.Fatalf("the active mutation = %d (%s), want the single writer to create the cluster", status, body)
			}
			if n := count(t, db, "SELECT count(*) FROM cluster"); n != 1 {
				t.Fatalf("clusters = %d, want the single cluster of the active manager", n)
			}
			if n := count(t, db, "SELECT count(*) FROM controller_epoch WHERE holder = ? AND epoch_value = ?", activeEpoch.Holder(), held); n != 1 {
				t.Fatalf("the active manager no longer holds epoch %d", held)
			}
		},
	},
}

func TestNegativeMatrix(t *testing.T) {
	t.Parallel()

	runSemanticTable(t, matrixCases)
}

type submitted struct {
	OperationID string `json:"operation_id"`
	State       string `json:"state"`
	Replayed    bool   `json:"replayed"`
}

func declaredDerivation(t *testing.T) privilege.Derivation {
	t.Helper()

	manifest, err := rolemanifest.Load("../../contracts/roles/starter-set.json", "../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the declared role manifest: %v", err)
	}
	return privilege.NewDerivation(manifest)
}

func matrixAttempts(t *testing.T, db *store.DB) *attempt.Manager {
	t.Helper()

	manager, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{value: 1}, Lease: time.Minute, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the attempt manager: %v", err)
	}
	return manager
}

func matrixOperations(t *testing.T, db *store.DB, attempts *attempt.Manager) *operation.Service {
	t.Helper()

	service, err := operation.New(operation.Options{DB: db, Epoch: holdingEpoch{value: 1}, Attempts: attempts, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	return service
}

func matrixSubmission(t *testing.T, service *operation.Service, key string) operation.Operation {
	t.Helper()

	result, err := service.Submit(context.Background(), matrixRequest(key, "running"))
	if err != nil {
		t.Fatalf("submit the operation: %v", err)
	}
	if result.Replayed {
		t.Fatalf("the first submission of %q is reported as a replay", key)
	}
	return result.Operation
}

func matrixRequest(key string, desiredState string) operation.Submission {
	return operation.Submission{
		Scope:          matrixCluster,
		IdempotencyKey: key,
		Kind:           operation.Kind("restart"),
		Plan: operation.Plan{Steps: []operation.Step{{
			Name: "start-datanode",
			Targets: []operation.Target{{
				Ref:          "datanode/" + matrixHost + "/dn7",
				DesiredState: desiredState,
				Probe:        operation.ProbeUnitActive,
				EffectClass:  operation.EffectObserveFirst,
			}},
		}}},
		Actor:     matrixActor,
		Effective: matrixActor,
	}
}

func claimFor(t *testing.T, attempts *attempt.Manager, agentID string) attempt.Claimed {
	t.Helper()

	claimed, err := attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: agentID, Host: matrixHost})
	if err != nil {
		t.Fatalf("claim for %s: %v", agentID, err)
	}
	return claimed
}

func intentOperation(t *testing.T, db *store.DB, intentID string) string {
	t.Helper()

	var operationID string
	query := db.Rebind("SELECT s.operation_id FROM target_intent i JOIN operation_step s ON s.step_id = i.step_id WHERE i.intent_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, intentID).Scan(&operationID); err != nil {
		t.Fatalf("read the operation of intent %s: %v", intentID, err)
	}
	return operationID
}

func conditionalClaim(t *testing.T, db *store.DB, intentID string, agentID string) int64 {
	t.Helper()

	result, err := db.SQL().ExecContext(context.Background(), db.Rebind("UPDATE target_intent SET holder = ?, fence = fence + 1 WHERE intent_id = ? AND state IN ('not_run', 'unresolved') AND (lease_expires_at IS NULL OR lease_expires_at < CURRENT_TIMESTAMP(6))"), agentID, intentID)
	if err != nil {
		t.Fatalf("run the conditional claim: %v", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		t.Fatalf("read the conditional claim outcome: %v", err)
	}
	return affected
}

func intentHolder(t *testing.T, db *store.DB, intentID string) (string, int64) {
	t.Helper()

	var holder sql.NullString
	var fence int64
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind("SELECT holder, fence FROM target_intent WHERE intent_id = ?"), intentID).Scan(&holder, &fence); err != nil {
		t.Fatalf("read the target intent holder: %v", err)
	}
	return holder.String, fence
}

func intentState(t *testing.T, db *store.DB, intentID string) (string, int64) {
	t.Helper()

	var state string
	var fence int64
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind("SELECT state, fence FROM target_intent WHERE intent_id = ?"), intentID).Scan(&state, &fence); err != nil {
		t.Fatalf("read the target intent state: %v", err)
	}
	return state, fence
}

func expireLease(t *testing.T, db *store.DB, intentID string) {
	t.Helper()

	now, err := db.Now(context.Background())
	if err != nil {
		t.Fatalf("read the database clock: %v", err)
	}
	if err := exec(t, db, "UPDATE target_intent SET lease_expires_at = ? WHERE intent_id = ?", now.Add(-time.Minute), intentID); err != nil {
		t.Fatalf("move the lease into the past: %v", err)
	}
}

func matrixOperationServer(t *testing.T, db *store.DB) *httptest.Server {
	t.Helper()

	attempts := matrixAttempts(t, db)
	registry := api.NewRegistry()
	operation.Register(registry, matrixOperations(t, db, attempts))

	server := httptest.NewServer(registry.Handler(stubAuthorizer{}))
	t.Cleanup(server.Close)
	return server
}

func clusterSubmitPath() string {
	return "/api/v1/clusters/" + matrixCluster + "/operations"
}

func matrixBody(key string, desiredState string) []byte {
	payload := map[string]any{
		"idempotency_key": key,
		"kind":            "restart",
		"plan": map[string]any{
			"steps": []any{map[string]any{
				"name": "start-datanode",
				"targets": []any{map[string]any{
					"ref":           "datanode/" + matrixHost + "/dn7",
					"desired_state": desiredState,
					"probe":         operation.ProbeUnitActive,
					"effect_class":  operation.EffectObserveFirst,
				}},
			}},
		},
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	return encoded
}

func postJSON(t *testing.T, server *httptest.Server, path string, payload []byte) (int, string) {
	t.Helper()

	response, err := http.Post(server.URL+path, "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read the response of %s: %v", path, err)
	}
	return response.StatusCode, string(body)
}

func submitResponse(t *testing.T, body string) submitted {
	t.Helper()

	var decoded submitted
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode the submit response %q: %v", body, err)
	}
	if decoded.OperationID == "" {
		t.Fatalf("the submit response carries no operation id: %s", body)
	}
	return decoded
}

func errorEnvelope(t *testing.T, body string) (string, map[string]any) {
	t.Helper()

	var decoded struct {
		Error struct {
			Code   string         `json:"code"`
			Params map[string]any `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode the refusal %q: %v", body, err)
	}
	return decoded.Error.Code, decoded.Error.Params
}

func embeddedStatement(t *testing.T, engine store.Engine, version string) string {
	t.Helper()

	for _, migration := range store.SchemaMigrations(engine) {
		if migration.Version == version {
			return migration.SQL
		}
	}
	t.Fatalf("%s has no embedded version %s", engine, version)
	return ""
}

func dropInterrupted(t *testing.T, db *store.DB) {
	t.Helper()

	mustExec(t, db, "DELETE FROM schema_migration WHERE version = ?", interruptedVersion)
	mustExec(t, db, "DROP TABLE IF EXISTS "+interruptedTable)
	if tableExists(t, db, interruptedTable) {
		t.Fatalf("%s still exists after it was dropped", interruptedTable)
	}
}

func tableExists(t *testing.T, db *store.DB, table string) bool {
	t.Helper()

	probe := "SELECT CASE WHEN EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = ?) THEN 1 ELSE 0 END"
	if db.Engine() == store.EngineMySQL {
		probe = "SELECT CASE WHEN EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?) THEN 1 ELSE 0 END"
	}
	return count(t, db, probe, table) == 1
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, arguments ...any) *sql.Row
}

func shiftedSession(t *testing.T, db *store.DB) *sql.Conn {
	t.Helper()

	ctx := context.Background()
	conn, err := db.SQL().Conn(ctx)
	if err != nil {
		t.Fatalf("take a separate connection: %v", err)
	}

	shift := "SET TIME ZONE 'Asia/Shanghai'"
	restore := "SET TIME ZONE 'UTC'"
	if db.Engine() == store.EngineMySQL {
		shift = "SET SESSION time_zone = '+08:00'"
		restore = "SET SESSION time_zone = '+00:00'"
	}
	if _, err := conn.ExecContext(ctx, shift); err != nil {
		_ = conn.Close()
		t.Fatalf("set the session time zone: %v", err)
	}
	t.Cleanup(func() {
		_, _ = conn.ExecContext(context.Background(), restore)
		_ = conn.Close()
	})
	return conn
}

func sessionOffsetSeconds(t *testing.T, engine store.Engine, q queryer) int64 {
	t.Helper()

	query := "SELECT EXTRACT(TIMEZONE FROM CURRENT_TIMESTAMP)::bigint"
	if engine == store.EngineMySQL {
		query = "SELECT TIMESTAMPDIFF(SECOND, UTC_TIMESTAMP(), CURRENT_TIMESTAMP())"
	}
	var offset int64
	if err := q.QueryRowContext(context.Background(), query).Scan(&offset); err != nil {
		t.Fatalf("read the session offset: %v", err)
	}
	return offset
}

func readLeaseExpiry(t *testing.T, engine store.Engine, q queryer, intentID string) time.Time {
	t.Helper()

	var expiry time.Time
	query := store.Bind(engine, "SELECT lease_expires_at FROM target_intent WHERE intent_id = ?")
	if err := q.QueryRowContext(context.Background(), query, intentID).Scan(&expiry); err != nil {
		t.Fatalf("read the lease expiry: %v", err)
	}
	return expiry.UTC()
}

func leaseLive(t *testing.T, engine store.Engine, q queryer, intentID string) int {
	t.Helper()

	var live int
	query := store.Bind(engine, "SELECT CASE WHEN lease_expires_at > CURRENT_TIMESTAMP(6) THEN 1 ELSE 0 END FROM target_intent WHERE intent_id = ?")
	if err := q.QueryRowContext(context.Background(), query, intentID).Scan(&live); err != nil {
		t.Fatalf("read the lease liveness: %v", err)
	}
	return live
}

func newEpoch(t *testing.T, db *store.DB) *epoch.Service {
	t.Helper()

	service, err := epoch.New(epoch.Options{DB: db, Lease: time.Minute, Heartbeat: 10 * time.Second})
	if err != nil {
		t.Fatalf("build the epoch service: %v", err)
	}
	return service
}

type managerFixture struct {
	db     *store.DB
	epoch  *epoch.Service
	server *httptest.Server
	client *http.Client
	guest  *http.Client
}

func newManagerFixture(t *testing.T, db *store.DB, authority *epoch.Service) *managerFixture {
	t.Helper()

	service, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           authority,
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}
	inventoryService, err := inventory.New(inventory.Options{DB: db, Epoch: authority})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}

	registry := app.Registry(app.Dependencies{Store: db, Auth: service, Epoch: authority, Inventory: inventoryService})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &managerFixture{db: db, epoch: authority, server: server, client: newClient(t), guest: newClient(t)}
}

func newClient(t *testing.T) *http.Client {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create a cookie jar: %v", err)
	}
	return &http.Client{Jar: jar, Timeout: 30 * time.Second}
}

func (f *managerFixture) do(t *testing.T, method string, path string, payload any, headers map[string]string) (int, string) {
	t.Helper()

	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("encode the request: %v", err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(context.Background(), method, f.server.URL+path, body)
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	response, err := f.client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read the response of %s: %v", path, err)
	}
	return response.StatusCode, string(raw)
}

func bearerHeader(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func bootstrapAdministrator(t *testing.T, f *managerFixture) {
	t.Helper()

	issued, err := auth.IssueBootstrapToken(context.Background(), f.db, time.Minute)
	if err != nil {
		t.Fatalf("issue the bootstrap token: %v", err)
	}
	status, body := f.do(t, http.MethodPost, "/api/v1/bootstrap", map[string]string{
		"token":    issued.Token,
		"username": matrixActor,
		"password": matrixPassword,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("bootstrap = %d (%s)", status, body)
	}
}

func signIn(t *testing.T, f *managerFixture) string {
	t.Helper()

	status, body := f.do(t, http.MethodPost, "/api/v1/session", map[string]string{
		"username": matrixActor,
		"password": matrixPassword,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("sign-in = %d (%s)", status, body)
	}
	var decoded struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode the sign-in response: %v", err)
	}
	if decoded.CSRFToken == "" {
		t.Fatal("the sign-in response carries no CSRF token")
	}
	return decoded.CSRFToken
}

func createToken(t *testing.T, f *managerFixture, csrf string) string {
	t.Helper()

	status, body := f.do(t, http.MethodPost, "/api/v1/tokens", map[string]string{"name": "matrix"}, map[string]string{auth.CSRFTokenHeader: csrf})
	if status != http.StatusCreated {
		t.Fatalf("create the bearer token = %d (%s)", status, body)
	}
	var decoded struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode the token response: %v", err)
	}
	if decoded.Token == "" {
		t.Fatal("the token response carries no token")
	}
	return decoded.Token
}
