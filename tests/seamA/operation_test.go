package seama_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/cli"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	managerOperationsPath = "/api/v1/operations"
	operationKind         = "restart"
	operationService      = "datanode"
	operationHostA        = "host-a.example"
	operationHostB        = "host-b.example"
	operationHostC        = "host-c.example"

	restartPlanSnapshot = `{"steps":[{"name":"stop-datanode","targets":[{"ref":"datanode/host-a.example/dn7","desired_state":"stopped","probe":"unit_inactive","effect_class":"observe_first"}]},{"name":"start-datanode","depends_on":["stop-datanode"],"targets":[{"ref":"datanode/host-a.example/dn7","desired_state":"running","probe":"unit_active","effect_class":"observe_first"},{"ref":"datanode/host-b.example/dn7","desired_state":"running","probe":"unit_active","effect_class":"observe_first"}]}]}`
)

func clusterOperationsPath(cluster string) string {
	return "/api/v1/clusters/" + cluster + "/operations"
}

func clusterOperationPath(cluster string, operationID string) string {
	return clusterOperationsPath(cluster) + "/" + operationID
}

func managerOperationPath(operationID string) string {
	return managerOperationsPath + "/" + operationID
}

func operationTarget(ref string, desiredState string, probe string, effectClass string) map[string]any {
	return map[string]any{
		"ref":           ref,
		"desired_state": desiredState,
		"probe":         probe,
		"effect_class":  effectClass,
	}
}

func restartPlan() map[string]any {
	return map[string]any{
		"steps": []any{
			map[string]any{
				"name": "stop-datanode",
				"targets": []any{
					operationTarget("datanode/"+operationHostA+"/dn7", "stopped", operation.ProbeUnitInactive, operation.EffectObserveFirst),
				},
			},
			map[string]any{
				"name":       "start-datanode",
				"depends_on": []any{"stop-datanode"},
				"targets": []any{
					operationTarget("datanode/"+operationHostA+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
					operationTarget("datanode/"+operationHostB+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
				},
			},
		},
	}
}

func hivePlan() map[string]any {
	return map[string]any{
		"steps": []any{
			map[string]any{
				"name": "restart-metastore",
				"targets": []any{
					operationTarget("hive-metastore/"+operationHostC+"/hms1", "running", operation.ProbeUnitActive, operation.EffectSafelyRetransmittable),
				},
			},
		},
	}
}

func submitBody(key string, plan map[string]any) map[string]any {
	return map[string]any{"idempotency_key": key, "kind": operationKind, "plan": plan}
}

func newOperationFixture(t *testing.T, db *store.DB) *fixture {
	t.Helper()
	return newOperationFixtureWith(t, db, holdingEpoch{})
}

func newOperationFixtureWith(t *testing.T, db *store.DB, authority auth.EpochAuthority) *fixture {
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
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: authority, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: authority, Attempts: attempts, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}

	registry := app.Registry(app.Dependencies{Store: db, Auth: service, Operation: operations})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts}
}

func operatorToken(t *testing.T, f *fixture) string {
	t.Helper()

	bootstrapAdministrator(t, f)
	return mintToken(t, f, managerUsername, managerPassword, "operator")
}

func submit(t *testing.T, f *fixture, token string, path string, body map[string]any) apiResponse {
	t.Helper()
	return f.do(t, newClient(t), http.MethodPost, path, body, bearer(token))
}

func read(t *testing.T, f *fixture, token string, path string) apiResponse {
	t.Helper()
	return f.do(t, newClient(t), http.MethodGet, path, nil, bearer(token))
}

func sha256Of(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])
}

func postOperation(server *httptest.Server, path string, body map[string]any, token string) (int, map[string]any, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, server.URL+path, bytes.NewReader(encoded))
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)

	response, err := server.Client().Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return 0, nil, err
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return response.StatusCode, nil, err
	}
	return response.StatusCode, decoded, nil
}

func counts(t *testing.T, value any) map[string]int {
	t.Helper()

	fields, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("counts = %v, want an object", value)
	}
	counted := make(map[string]int, len(fields))
	for name, entry := range fields {
		number, ok := entry.(float64)
		if !ok {
			t.Fatalf("count %q = %v, want a number", name, entry)
		}
		counted[name] = int(number)
	}
	return counted
}

func object(t *testing.T, value any) map[string]any {
	t.Helper()

	fields, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", value)
	}
	return fields
}

func items(t *testing.T, value any) []any {
	t.Helper()

	list, ok := value.([]any)
	if !ok {
		t.Fatalf("%v is not a list", value)
	}
	return list
}

func stepProgress(t *testing.T, response apiResponse, ordinal int) map[string]any {
	t.Helper()

	progress := object(t, response.Body["progress"])
	steps := items(t, progress["steps"])
	if ordinal > len(steps) {
		t.Fatalf("progress carries %d steps, want step %d: %s", len(steps), ordinal, response.Raw)
	}
	return object(t, steps[ordinal-1])
}

func TestSubmitRecordsTheApprovedIntent(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-approved", restartPlan()))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")
		if field(t, submitted, "state") != operation.StateApproved {
			t.Fatalf("state = %v, want %s", submitted.Body["state"], operation.StateApproved)
		}
		if submitted.Body["replayed"] != false {
			t.Fatalf("replayed = %v, want false", submitted.Body["replayed"])
		}
		if submitted.Body["cross_cluster_impact"] != false {
			t.Fatalf("cross_cluster_impact = %v, want false", submitted.Body["cross_cluster_impact"])
		}

		var snapshot, planDigest, requestDigest, requestedBy, approvedBy, storedScope, storedKind, storedState string
		var approvedAt time.Time
		var controllerEpoch int64
		query := store.Bind(db.Engine(), "SELECT scope, kind, state, plan_snapshot, plan_digest, request_digest, requested_by, approved_by, approved_at, controller_epoch FROM operation WHERE operation_id = ?")
		if err := db.SQL().QueryRowContext(context.Background(), query, operationID).Scan(
			&storedScope, &storedKind, &storedState, &snapshot, &planDigest, &requestDigest,
			&requestedBy, &approvedBy, &approvedAt, &controllerEpoch,
		); err != nil {
			t.Fatalf("read the operation: %v", err)
		}
		if storedScope != clusterA || storedKind != operationKind || storedState != operation.StateApproved {
			t.Fatalf("operation = %s/%s/%s", storedScope, storedKind, storedState)
		}
		if snapshot != restartPlanSnapshot {
			t.Fatalf("plan_snapshot = %s", snapshot)
		}
		if planDigest != sha256Of(restartPlanSnapshot) {
			t.Fatalf("plan_digest = %s, want the SHA-256 of the snapshot", planDigest)
		}
		if requestDigest == "" || requestDigest == planDigest {
			t.Fatalf("request_digest = %q, want a digest over the whole request", requestDigest)
		}
		if requestedBy != managerUsername || approvedBy != managerUsername {
			t.Fatalf("requested_by/approved_by = %s/%s", requestedBy, approvedBy)
		}
		if approvedAt.IsZero() {
			t.Fatal("the operation carries no approved_at")
		}
		if controllerEpoch != 1 {
			t.Fatalf("controller_epoch = %d, want 1", controllerEpoch)
		}

		steps := store.Bind(db.Engine(), "SELECT ordinal, name FROM operation_step WHERE operation_id = ? ORDER BY ordinal")
		rows, err := db.SQL().QueryContext(context.Background(), steps, operationID)
		if err != nil {
			t.Fatalf("read the steps: %v", err)
		}
		var names []string
		for rows.Next() {
			var ordinal int
			var name string
			if err := rows.Scan(&ordinal, &name); err != nil {
				t.Fatalf("read a step: %v", err)
			}
			names = append(names, name)
		}
		_ = rows.Close()
		if strings.Join(names, ",") != "stop-datanode,start-datanode" {
			t.Fatalf("steps = %v, want the approved order", names)
		}

		joined := "SELECT count(*) FROM target_intent t JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ?"
		if got := count(t, db, joined, operationID); got != 3 {
			t.Fatalf("target intents = %d, want 3", got)
		}
		if got := count(t, db, joined+" AND t.state = ? AND t.fence = 0 AND t.attempt_count = 0", operationID, operation.StateNotRun); got != 3 {
			t.Fatalf("not_run intents with fence 0 and no attempt = %d, want 3", got)
		}
		if got := count(t, db, joined+" AND t.service = ? AND t.host = ?", operationID, operationService, operationHostB); got != 1 {
			t.Fatalf("intents for %s/%s = %d, want 1", operationService, operationHostB, got)
		}
		if got := count(t, db, "SELECT count(*) FROM attempt"); got != 0 {
			t.Fatalf("attempts = %d, want none", got)
		}

		chain := auditChain(t, db)
		submittedRow := requireLastAudit(t, chain, "operation_submit")
		if submittedRow.ObjectID != operationID || submittedRow.Actor != managerUsername || submittedRow.Scope != clusterA {
			t.Fatalf("operation_submit row = %+v", submittedRow)
		}
		if submittedRow.Effective != managerUsername {
			t.Fatalf("effective identity = %q, want the submitting principal", submittedRow.Effective)
		}
		if submittedRow.Detail["plan_digest"] != planDigest || submittedRow.Detail["request_digest"] != requestDigest {
			t.Fatalf("operation_submit detail = %v", submittedRow.Detail)
		}
		if submittedRow.Detail["cross_cluster_impact"] != false {
			t.Fatalf("cross_cluster_impact = %v, want false", submittedRow.Detail["cross_cluster_impact"])
		}
		if got := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND object_id = ? AND controller_epoch = 1", "operation_submit", operationID); got != 1 {
			t.Fatalf("operation_submit rows with the controller epoch = %d, want 1", got)
		}

		for _, path := range []string{clusterOperationPath(clusterA, operationID), clusterOperationPath(clusterA, operationID)} {
			viewed := read(t, f, token, path)
			if viewed.Status != http.StatusOK {
				t.Fatalf("read status = %d (%s)", viewed.Status, viewed.Raw)
			}
			if field(t, viewed, "state") != operation.StateApproved {
				t.Fatalf("state after a read = %v, want %s", viewed.Body["state"], operation.StateApproved)
			}
			if field(t, viewed, "plan_digest") != planDigest {
				t.Fatalf("plan_digest = %v", viewed.Body["plan_digest"])
			}
			if got := count(t, db, "SELECT count(*) FROM operation WHERE operation_id = ? AND state = ?", operationID, operation.StateApproved); got != 1 {
				t.Fatalf("the read changed the operation state")
			}
		}
		if got := count(t, db, joined+" AND t.state = ?", operationID, operation.StateNotRun); got != 3 {
			t.Fatalf("intents after two reads = %d not_run, want 3", got)
		}
		if got := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND object_id = ?", "operation_submit", operationID); got != 1 {
			t.Fatalf("operation_submit rows after two reads = %d, want 1", got)
		}
	})
}

func TestSubmitReplaysTheRecordedOperation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		first := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-replay", restartPlan()))
		if first.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", first.Status, first.Raw)
		}
		operationID := field(t, first, "operation_id")

		replayed := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-replay", restartPlan()))
		if replayed.Status != http.StatusCreated {
			t.Fatalf("replay status = %d (%s)", replayed.Status, replayed.Raw)
		}
		if replayed.Body["replayed"] != true {
			t.Fatalf("replayed = %v, want true", replayed.Body["replayed"])
		}
		if field(t, replayed, "operation_id") != operationID {
			t.Fatalf("replay operation_id = %v, want %s", replayed.Body["operation_id"], operationID)
		}
		if field(t, replayed, "state") != operation.StateApproved {
			t.Fatalf("replay state = %v", replayed.Body["state"])
		}

		changed := map[string]any{
			"steps": []any{
				map[string]any{
					"name": "stop-datanode",
					"targets": []any{
						operationTarget("datanode/"+operationHostA+"/dn7", "stopped", operation.ProbeUnitInactive, operation.EffectObserveFirst),
						operationTarget("datanode/"+operationHostB+"/dn7", "stopped", operation.ProbeUnitInactive, operation.EffectObserveFirst),
					},
				},
			},
		}
		mismatched := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-replay", changed))
		requireRefusal(t, mismatched, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, mismatched)
		if params["reason"] != operation.ReasonIdempotencyMismatch {
			t.Fatalf("mismatch params = %v, want the idempotency reason", params)
		}

		readerID := seedIdentity(t, db, "reader@example", readerPassword)
		seedGrant(t, db, readerID, clusterA, "write", "operation")
		readerToken := mintToken(t, f, "reader@example", readerPassword, "reader")
		foreign := submit(t, f, readerToken, clusterOperationsPath(clusterA), submitBody("key-replay", restartPlan()))
		requireRefusal(t, foreign, http.StatusConflict, api.CodeConflict)
		if _, params := refusal(t, foreign); params["reason"] != operation.ReasonIdempotencyMismatch {
			t.Fatalf("foreign requester params = %v, want the idempotency reason", params)
		}

		if got := count(t, db, "SELECT count(*) FROM operation WHERE idempotency_key = ?", "key-replay"); got != 1 {
			t.Fatalf("operations with the key = %d, want 1", got)
		}
		if got := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND object_id = ?", "operation_submit", operationID); got != 1 {
			t.Fatalf("operation_submit rows = %d, want 1", got)
		}
		if got := count(t, db, "SELECT count(*) FROM attempt"); got != 0 {
			t.Fatalf("attempts = %d, want none", got)
		}
	})
}

func TestLostCommitResolvesToTheRecordedOperation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		first := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-commit", restartPlan()))
		if first.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", first.Status, first.Raw)
		}
		operationID := field(t, first, "operation_id")

		repeated := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-commit", restartPlan()))
		if repeated.Status != http.StatusCreated {
			t.Fatalf("repeat status = %d (%s)", repeated.Status, repeated.Raw)
		}
		if field(t, repeated, "operation_id") != operationID {
			t.Fatalf("the repeat call resolved to %v, want %s", repeated.Body["operation_id"], operationID)
		}
		if repeated.Body["replayed"] != true {
			t.Fatalf("replayed = %v, want true", repeated.Body["replayed"])
		}
		if got := count(t, db, "SELECT count(*) FROM operation"); got != 1 {
			t.Fatalf("operations = %d, want the single recorded operation", got)
		}
		if got := count(t, db, "SELECT count(*) FROM operation_step"); got != 2 {
			t.Fatalf("steps = %d, want the recorded two", got)
		}
		if got := count(t, db, "SELECT count(*) FROM target_intent"); got != 3 {
			t.Fatalf("target intents = %d, want the recorded three", got)
		}
		if got := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "operation_submit"); got != 1 {
			t.Fatalf("operation_submit rows = %d, want 1", got)
		}
		if got := count(t, db, "SELECT count(*) FROM attempt"); got != 0 {
			t.Fatalf("attempts = %d, want none", got)
		}
	})
}

func TestConcurrentSubmitResolvesToOneOperation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		type submission struct {
			status int
			body   map[string]any
			err    error
		}
		outcomes := make([]submission, 2)
		var wait sync.WaitGroup
		for index := range outcomes {
			wait.Add(1)
			go func(index int) {
				defer wait.Done()
				status, body, err := postOperation(f.server, clusterOperationsPath(clusterA), submitBody("key-concurrent", restartPlan()), token)
				outcomes[index] = submission{status: status, body: body, err: err}
			}(index)
		}
		wait.Wait()

		identifiers := make([]string, len(outcomes))
		for index, item := range outcomes {
			if item.err != nil {
				t.Fatalf("submit %d: %v", index, item.err)
			}
			if item.status != http.StatusCreated {
				t.Fatalf("submit %d status = %d (%v)", index, item.status, item.body)
			}
			identifier, ok := item.body["operation_id"].(string)
			if !ok {
				t.Fatalf("submit %d carries no operation_id: %v", index, item.body)
			}
			identifiers[index] = identifier
		}
		if identifiers[0] != identifiers[1] {
			t.Fatalf("concurrent submits resolved to %v and %v, want one operation", identifiers[0], identifiers[1])
		}
		if got := count(t, db, "SELECT count(*) FROM operation WHERE idempotency_key = ?", "key-concurrent"); got != 1 {
			t.Fatalf("operations with the key = %d, want 1", got)
		}
		if got := count(t, db, "SELECT count(*) FROM target_intent"); got != 3 {
			t.Fatalf("target intents = %d, want the recorded three", got)
		}
		if got := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND object_id = ?", "operation_submit", identifiers[0]); got != 1 {
			t.Fatalf("operation_submit rows = %d, want 1", got)
		}
	})
}

func TestProgressIsDerivedPerStepAndPerTarget(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-progress", restartPlan()))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")

		initial := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if initial.Status != http.StatusOK {
			t.Fatalf("read status = %d (%s)", initial.Status, initial.Raw)
		}
		progress := object(t, initial.Body["progress"])
		if progress["total"] != float64(3) {
			t.Fatalf("progress total = %v, want 3", progress["total"])
		}
		if counts(t, progress["counts"])[operation.StateNotRun] != 3 {
			t.Fatalf("progress counts = %v, want three not_run targets", progress["counts"])
		}

		steps := store.Bind(db.Engine(), "SELECT step_id, name FROM operation_step WHERE operation_id = ? ORDER BY ordinal")
		rows, err := db.SQL().QueryContext(context.Background(), steps, operationID)
		if err != nil {
			t.Fatalf("read the steps: %v", err)
		}
		stepIDs := map[string]string{}
		for rows.Next() {
			var stepID, name string
			if err := rows.Scan(&stepID, &name); err != nil {
				t.Fatalf("read a step: %v", err)
			}
			stepIDs[name] = stepID
		}
		_ = rows.Close()

		move := store.Bind(db.Engine(), "UPDATE target_intent SET state = ? WHERE step_id = ? AND target_ref = ?")
		execute(t, db, move, operation.StateCompleted, stepIDs["stop-datanode"], "datanode/"+operationHostA+"/dn7")
		execute(t, db, move, operation.StateClaimed, stepIDs["start-datanode"], "datanode/"+operationHostB+"/dn7")

		derived := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if derived.Status != http.StatusOK {
			t.Fatalf("read status = %d (%s)", derived.Status, derived.Raw)
		}
		overall := counts(t, object(t, derived.Body["progress"])["counts"])
		if overall[operation.StateCompleted] != 1 || overall[operation.StateClaimed] != 1 || overall[operation.StateNotRun] != 1 {
			t.Fatalf("overall counts = %v, want one completed, one claimed and one not_run", overall)
		}

		stopStep := counts(t, stepProgress(t, derived, 1)["counts"])
		if stopStep[operation.StateCompleted] != 1 || stopStep[operation.StateNotRun] != 0 {
			t.Fatalf("first step counts = %v", stopStep)
		}
		startStep := counts(t, stepProgress(t, derived, 2)["counts"])
		if startStep[operation.StateClaimed] != 1 || startStep[operation.StateNotRun] != 1 {
			t.Fatalf("second step counts = %v", startStep)
		}

		states := map[string]string{}
		for _, step := range items(t, derived.Body["steps"]) {
			fields := object(t, step)
			for _, intent := range items(t, fields["intents"]) {
				entry := object(t, intent)
				states[fields["name"].(string)+" "+entry["ref"].(string)] = entry["state"].(string)
			}
		}
		if states["stop-datanode datanode/"+operationHostA+"/dn7"] != operation.StateCompleted {
			t.Fatalf("target states = %v", states)
		}
		if states["start-datanode datanode/"+operationHostB+"/dn7"] != operation.StateClaimed {
			t.Fatalf("target states = %v", states)
		}
		if states["start-datanode datanode/"+operationHostA+"/dn7"] != operation.StateNotRun {
			t.Fatalf("target states = %v", states)
		}
		if got := count(t, db, "SELECT count(*) FROM target_intent WHERE state = ?", operation.StateClaimed); got != 1 {
			t.Fatalf("claimed intents after the reads = %d, want 1", got)
		}
	})
}

func TestHistoryPerClusterServiceAndHost(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		first := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-history-one", restartPlan()))
		if first.Status != http.StatusCreated {
			t.Fatalf("first submit status = %d (%s)", first.Status, first.Raw)
		}
		time.Sleep(2 * time.Millisecond)
		second := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-history-two", hivePlan()))
		if second.Status != http.StatusCreated {
			t.Fatalf("second submit status = %d (%s)", second.Status, second.Raw)
		}
		foreign := submit(t, f, token, clusterOperationsPath(clusterB), submitBody("key-history-three", restartPlan()))
		if foreign.Status != http.StatusCreated {
			t.Fatalf("foreign submit status = %d (%s)", foreign.Status, foreign.Raw)
		}

		firstID := field(t, first, "operation_id")
		secondID := field(t, second, "operation_id")

		all := read(t, f, token, clusterOperationsPath(clusterA))
		if all.Status != http.StatusOK {
			t.Fatalf("history status = %d (%s)", all.Status, all.Raw)
		}
		listed := items(t, all.Body["operations"])
		if len(listed) != 2 {
			t.Fatalf("history = %d entries, want 2: %s", len(listed), all.Raw)
		}
		if object(t, listed[0])["operation_id"] != secondID || object(t, listed[1])["operation_id"] != firstID {
			t.Fatalf("history order = %v, want the newest first", listed)
		}

		byService := read(t, f, token, clusterOperationsPath(clusterA)+"?service=hive-metastore")
		if got := items(t, byService.Body["operations"]); len(got) != 1 || object(t, got[0])["operation_id"] != secondID {
			t.Fatalf("history for service hive = %s", byService.Raw)
		}
		byHost := read(t, f, token, clusterOperationsPath(clusterA)+"?host="+operationHostB)
		if got := items(t, byHost.Body["operations"]); len(got) != 1 || object(t, got[0])["operation_id"] != firstID {
			t.Fatalf("history for host %s = %s", operationHostB, byHost.Raw)
		}
		byBoth := read(t, f, token, clusterOperationsPath(clusterA)+"?service=hdfs&host="+operationHostC)
		if got := items(t, byBoth.Body["operations"]); len(got) != 0 {
			t.Fatalf("history for the wrong service and host = %s", byBoth.Raw)
		}
		byState := read(t, f, token, clusterOperationsPath(clusterA)+"?state="+operation.StateApproved)
		if got := items(t, byState.Body["operations"]); len(got) != 2 {
			t.Fatalf("history for the approved state = %s", byState.Raw)
		}
		byOtherState := read(t, f, token, clusterOperationsPath(clusterA)+"?state="+operation.StateCompleted)
		if got := items(t, byOtherState.Body["operations"]); len(got) != 0 {
			t.Fatalf("history for the completed state = %s", byOtherState.Raw)
		}
		limited := read(t, f, token, clusterOperationsPath(clusterA)+"?limit=1")
		if got := items(t, limited.Body["operations"]); len(got) != 1 || object(t, got[0])["operation_id"] != secondID {
			t.Fatalf("limited history = %s", limited.Raw)
		}

		unknownState := read(t, f, token, clusterOperationsPath(clusterA)+"?state=bogus")
		requireRefusal(t, unknownState, http.StatusBadRequest, api.CodeInvalidRequest)
		if _, params := refusal(t, unknownState); params["field"] != "state" {
			t.Fatalf("unknown state params = %v", params)
		}
		badLimit := read(t, f, token, clusterOperationsPath(clusterA)+"?limit=nine")
		requireRefusal(t, badLimit, http.StatusBadRequest, api.CodeInvalidRequest)
		if _, params := refusal(t, badLimit); params["field"] != "limit" {
			t.Fatalf("bad limit params = %v", params)
		}
		zeroLimit := read(t, f, token, clusterOperationsPath(clusterA)+"?limit=0")
		requireRefusal(t, zeroLimit, http.StatusBadRequest, api.CodeInvalidRequest)
	})
}

func TestOperationScopeIsolation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-scope", restartPlan()))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")

		elsewhere := read(t, f, token, clusterOperationPath(clusterB, operationID))
		requireRefusal(t, elsewhere, http.StatusNotFound, api.CodeNotFound)

		wide := read(t, f, token, managerOperationPath(operationID))
		requireRefusal(t, wide, http.StatusNotFound, api.CodeNotFound)

		scopedID := seedIdentity(t, db, "scoped@example", readerPassword)
		seedGrant(t, db, scopedID, clusterA, "write", "operation")
		seedGrant(t, db, scopedID, clusterA, "read", "operation")
		scoped := mintToken(t, f, "scoped@example", readerPassword, "scoped")

		refused := submit(t, f, scoped, managerOperationsPath, submitBody("key-scope-wide", restartPlan()))
		requireRefusal(t, refused, http.StatusForbidden, api.CodeForbidden)
		if denial := requireLastAudit(t, auditChain(t, db), "deny"); denial.Scope != "*" || denial.Detail["required_scope"] != "*" {
			t.Fatalf("denial = %+v, want the cross-cluster scope", denial)
		}

		crossed := submit(t, f, scoped, clusterOperationsPath(clusterB), submitBody("key-scope-other", restartPlan()))
		requireRefusal(t, crossed, http.StatusForbidden, api.CodeForbidden)

		own := read(t, f, scoped, clusterOperationPath(clusterA, operationID))
		if own.Status != http.StatusOK {
			t.Fatalf("status in %s = %d (%s)", clusterA, own.Status, own.Raw)
		}
		if got := count(t, db, "SELECT count(*) FROM operation WHERE scope = ?", clusterB); got != 0 {
			t.Fatalf("operations in %s = %d, want none", clusterB, got)
		}
	})
}

func TestManagerWideOperationRecordsTheCrossClusterImpact(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, managerOperationsPath, submitBody("key-wide", restartPlan()))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		if submitted.Body["cross_cluster_impact"] != true {
			t.Fatalf("cross_cluster_impact = %v, want true", submitted.Body["cross_cluster_impact"])
		}
		operationID := field(t, submitted, "operation_id")

		if got := count(t, db, "SELECT count(*) FROM operation WHERE operation_id = ? AND scope = ?", operationID, "*"); got != 1 {
			t.Fatalf("the Manager-wide operation is not recorded with scope *")
		}
		row := requireLastAudit(t, auditChain(t, db), "operation_submit")
		if row.Scope != "*" || row.Detail["cross_cluster_impact"] != true {
			t.Fatalf("operation_submit row = %+v, want the cross-cluster impact", row)
		}

		wideRead := read(t, f, token, managerOperationPath(operationID))
		if wideRead.Status != http.StatusOK {
			t.Fatalf("read status = %d (%s)", wideRead.Status, wideRead.Raw)
		}
		if field(t, wideRead, "scope") != "*" {
			t.Fatalf("scope = %v, want *", wideRead.Body["scope"])
		}
	})
}

func TestInvalidPlansAreRefusedAndWriteNothing(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		cyclic := map[string]any{"steps": []any{
			map[string]any{"name": "first", "depends_on": []any{"second"}, "targets": []any{operationTarget("datanode/"+operationHostA+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst)}},
			map[string]any{"name": "second", "depends_on": []any{"first"}, "targets": []any{operationTarget("datanode/"+operationHostB+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst)}},
		}}
		unresolved := map[string]any{"steps": []any{
			map[string]any{"name": "only", "depends_on": []any{"missing"}, "targets": []any{operationTarget("datanode/"+operationHostA+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst)}},
		}}
		unknownProbe := map[string]any{"steps": []any{
			map[string]any{"name": "only", "targets": []any{operationTarget("datanode/"+operationHostA+"/dn7", "running", "systemd_active", operation.EffectObserveFirst)}},
		}}
		unknownEffect := map[string]any{"steps": []any{
			map[string]any{"name": "only", "targets": []any{operationTarget("datanode/"+operationHostA+"/dn7", "running", operation.ProbeUnitActive, "idempotent")}},
		}}
		badRef := map[string]any{"steps": []any{
			map[string]any{"name": "only", "targets": []any{operationTarget(operationHostA+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst)}},
		}}
		emptyRefPart := map[string]any{"steps": []any{
			map[string]any{"name": "only", "targets": []any{operationTarget("datanode//dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst)}},
		}}
		fourPartRef := map[string]any{"steps": []any{
			map[string]any{"name": "only", "targets": []any{operationTarget("datanode/"+operationHostA+"/dn7/sub", "running", operation.ProbeUnitActive, operation.EffectObserveFirst)}},
		}}
		emptySteps := map[string]any{"steps": []any{}}
		emptyTargets := map[string]any{"steps": []any{
			map[string]any{"name": "only", "targets": []any{}},
		}}
		duplicateStep := map[string]any{"steps": []any{
			map[string]any{"name": "only", "targets": []any{operationTarget("datanode/"+operationHostA+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst)}},
			map[string]any{"name": "only", "targets": []any{operationTarget("datanode/"+operationHostB+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst)}},
		}}
		duplicateTarget := map[string]any{"steps": []any{
			map[string]any{"name": "only", "targets": []any{
				operationTarget("datanode/"+operationHostA+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
				operationTarget("datanode/"+operationHostA+"/dn7", "stopped", operation.ProbeUnitInactive, operation.EffectObserveFirst),
			}},
		}}

		cases := []struct {
			name   string
			body   map[string]any
			field  string
			reason string
		}{
			{name: "cyclic dependencies", body: submitBody("key-invalid-cycle", cyclic), field: "plan.steps[0].depends_on", reason: operation.ReasonCycle},
			{name: "an unresolved dependency", body: submitBody("key-invalid-unresolved", unresolved), field: "plan.steps[0].depends_on[0]", reason: operation.ReasonUnresolved},
			{name: "an unknown probe", body: submitBody("key-invalid-probe", unknownProbe), field: "plan.steps[0].targets[0].probe", reason: operation.ReasonUnknown},
			{name: "an unknown effect class", body: submitBody("key-invalid-effect", unknownEffect), field: "plan.steps[0].targets[0].effect_class", reason: operation.ReasonUnknown},
			{name: "a two-part reference", body: submitBody("key-invalid-ref", badRef), field: "plan.steps[0].targets[0].ref", reason: operation.ReasonMalformed},
			{name: "an empty reference part", body: submitBody("key-invalid-ref-part", emptyRefPart), field: "plan.steps[0].targets[0].ref", reason: operation.ReasonMalformed},
			{name: "a four-part reference", body: submitBody("key-invalid-ref-long", fourPartRef), field: "plan.steps[0].targets[0].ref", reason: operation.ReasonMalformed},
			{name: "no steps", body: submitBody("key-invalid-empty", emptySteps), field: "plan.steps", reason: operation.ReasonRequired},
			{name: "no targets", body: submitBody("key-invalid-targets", emptyTargets), field: "plan.steps[0].targets", reason: operation.ReasonRequired},
			{name: "a duplicate step name", body: submitBody("key-invalid-duplicate", duplicateStep), field: "plan.steps[1].name", reason: operation.ReasonDuplicate},
			{name: "a duplicate target", body: submitBody("key-invalid-target", duplicateTarget), field: "plan.steps[0].targets[1].ref", reason: operation.ReasonDuplicate},
			{name: "no idempotency key", body: map[string]any{"kind": operationKind, "plan": restartPlan()}, field: "idempotency_key", reason: operation.ReasonRequired},
			{name: "no kind", body: map[string]any{"idempotency_key": "key-invalid-kind", "plan": restartPlan()}, field: "kind", reason: operation.ReasonRequired},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				response := submit(t, f, token, clusterOperationsPath(clusterA), tc.body)
				requireRefusal(t, response, http.StatusBadRequest, api.CodeInvalidRequest)
				if _, params := refusal(t, response); params["field"] != tc.field || params["reason"] != tc.reason {
					t.Fatalf("params = %v, want field %s with reason %s", params, tc.field, tc.reason)
				}
			})
		}

		if got := count(t, db, "SELECT count(*) FROM operation"); got != 0 {
			t.Fatalf("operations = %d, want none", got)
		}
		if got := count(t, db, "SELECT count(*) FROM operation_step"); got != 0 {
			t.Fatalf("steps = %d, want none", got)
		}
		if got := count(t, db, "SELECT count(*) FROM target_intent"); got != 0 {
			t.Fatalf("target intents = %d, want none", got)
		}
		if got := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "operation_submit"); got != 0 {
			t.Fatalf("operation_submit rows = %d, want none", got)
		}
	})
}

func TestOperationSubmissionRequiresTheControllerEpoch(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		writer := newAuthority(t, db, 30*time.Second, 10*time.Second)
		takeEpoch(t, writer)
		standby := newAuthority(t, db, 30*time.Second, 10*time.Second)
		takeEpoch(t, standby)
		if writer.Holds() == standby.Holds() {
			t.Fatalf("epoch roles = %v/%v, want exactly one writer", writer.Holds(), standby.Holds())
		}

		active := newOperationFixtureWith(t, db, writer)
		reader := newOperationFixtureWith(t, db, standby)
		token := operatorToken(t, active)

		refused := submit(t, reader, token, clusterOperationsPath(clusterA), submitBody("key-epoch", restartPlan()))
		requireRefusal(t, refused, http.StatusForbidden, api.CodeForbidden)
		if _, params := refusal(t, refused); params["reason"] != "epoch_not_held" {
			t.Fatalf("refusal params = %v, want reason epoch_not_held", params)
		}
		if denial := requireLastAudit(t, auditChain(t, db), "deny"); denial.ObjectID != "submitClusterOperation" || denial.Detail["reason"] != "epoch_not_held" {
			t.Fatalf("denial = %+v, want the audited epoch refusal", denial)
		}
		if got := count(t, db, "SELECT count(*) FROM operation"); got != 0 {
			t.Fatalf("operations = %d, want none", got)
		}

		submitted := submit(t, active, token, clusterOperationsPath(clusterA), submitBody("key-epoch", restartPlan()))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")

		viewed := read(t, reader, token, clusterOperationPath(clusterA, operationID))
		if viewed.Status != http.StatusOK {
			t.Fatalf("standby read status = %d (%s)", viewed.Status, viewed.Raw)
		}
		if field(t, viewed, "state") != operation.StateApproved {
			t.Fatalf("standby read state = %v", viewed.Body["state"])
		}
	})
}

func TestOperationCommandLinePath(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		body, err := json.Marshal(submitBody("key-cli", restartPlan()))
		if err != nil {
			t.Fatalf("encode the plan: %v", err)
		}

		submitOut := &bytes.Buffer{}
		submitErr := &bytes.Buffer{}
		if err := cli.Execute([]string{
			"submitClusterOperation",
			"--cluster", clusterA,
			"--body", string(body),
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, submitOut, submitErr); err != nil {
			t.Fatalf("submitClusterOperation: %v (%s)", err, submitErr.String())
		}
		submitted := submitOut.String()
		var created struct {
			OperationID string `json:"operation_id"`
			State       string `json:"state"`
			Replayed    bool   `json:"replayed"`
		}
		if err := json.Unmarshal([]byte(submitted), &created); err != nil {
			t.Fatalf("submit output %q is not JSON: %v", submitted, err)
		}
		if created.State != operation.StateApproved || created.Replayed || created.OperationID == "" {
			t.Fatalf("submit output = %s", submitted)
		}

		viewOut := &bytes.Buffer{}
		viewErr := &bytes.Buffer{}
		if err := cli.Execute([]string{
			"getClusterOperation",
			"--cluster", clusterA,
			"--operation_id", created.OperationID,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, viewOut, viewErr); err != nil {
			t.Fatalf("getClusterOperation: %v (%s)", err, viewErr.String())
		}
		readOut := viewOut.String()
		var viewed struct {
			OperationID string `json:"operation_id"`
			State       string `json:"state"`
			Steps       []any  `json:"steps"`
		}
		if err := json.Unmarshal([]byte(readOut), &viewed); err != nil {
			t.Fatalf("read output %q is not JSON: %v", readOut, err)
		}
		if viewed.OperationID != created.OperationID || viewed.State != operation.StateApproved || len(viewed.Steps) != 2 {
			t.Fatalf("read output = %s", readOut)
		}

		listOut := &bytes.Buffer{}
		listErr := &bytes.Buffer{}
		if err := cli.Execute([]string{
			"listClusterOperations",
			"--cluster", clusterA,
			"--service", operationService,
			"--host", operationHostA,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, listOut, listErr); err != nil {
			t.Fatalf("listClusterOperations: %v (%s)", err, listErr.String())
		}
		listed := listOut.String()
		var history struct {
			Operations []struct {
				OperationID string `json:"operation_id"`
			} `json:"operations"`
		}
		if err := json.Unmarshal([]byte(listed), &history); err != nil {
			t.Fatalf("history output %q is not JSON: %v", listed, err)
		}
		if len(history.Operations) != 1 || history.Operations[0].OperationID != created.OperationID {
			t.Fatalf("history output = %s", listed)
		}
	})
}
