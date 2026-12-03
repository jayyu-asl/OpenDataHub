package t0_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const t0Operator = "operator-b@example"

func runTWOCL(t *testing.T) {
	clearRecord(t, t0CaseTWOCL)

	observed := make([]string, 0, 12)
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		first := openMigrated(t, database)
		secondDatabase := storetest.Create(t, database.Engine)
		second := openMigrated(t, secondDatabase)

		one := newFixture(t, first, database.DSN)
		two := newFixture(t, second, secondDatabase.DSN)
		oneHeld := one.take(t)
		twoHeld := two.take(t)
		one.bootstrap(t)
		two.bootstrap(t)
		oneToken := one.createToken(t, one.client, one.signIn(t, one.client, t0Actor, t0Password))
		twoToken := two.createToken(t, two.client, two.signIn(t, two.client, t0Actor, t0Password))

		status, body := one.do(t, one.client, http.MethodPost, "/api/v1/clusters", map[string]string{"name": t0Cluster}, bearerHeader(oneToken))
		if status != http.StatusCreated {
			t.Fatalf("the cluster of the first deployment = %d (%s)", status, body)
		}
		status, body = two.do(t, two.client, http.MethodPost, "/api/v1/clusters", map[string]string{"name": t0SecondHalf}, bearerHeader(twoToken))
		if status != http.StatusCreated {
			t.Fatalf("the cluster of the second deployment = %d (%s)", status, body)
		}

		status, body = one.do(t, one.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/operations", operationBody("two-cl-one"), bearerHeader(oneToken))
		if status != http.StatusCreated {
			t.Fatalf("the action in the first cluster = %d (%s)", status, body)
		}
		operationID := operationIDOf(t, body)
		status, body = one.do(t, one.client, http.MethodGet, "/api/v1/clusters/"+t0Cluster+"/operations/"+operationID, nil, bearerHeader(oneToken))
		if status != http.StatusOK {
			t.Fatalf("reading the action in its own deployment = %d (%s)", status, body)
		}

		seedIdentity(t, second, t0Operator)
		seedGrant(t, second, t0Operator, t0SecondHalf)
		scoped := newClient(t)
		scopedToken := two.createToken(t, scoped, two.signIn(t, scoped, t0Operator, t0Password))

		status, body = two.do(t, scoped, http.MethodGet, "/api/v1/clusters/"+t0Cluster+"/operations", nil, bearerHeader(scopedToken))
		if status != http.StatusForbidden {
			t.Fatalf("the cross-scope action = %d (%s), want 403", status, body)
		}
		if !strings.Contains(body, `"code":"forbidden"`) {
			t.Fatalf("the cross-scope refusal = %s", body)
		}
		status, body = two.do(t, scoped, http.MethodPost, "/api/v1/operations", operationBody("two-cl-cross"), bearerHeader(scopedToken))
		if status != http.StatusForbidden {
			t.Fatalf("the Manager-wide action = %d (%s), want 403", status, body)
		}
		if !strings.Contains(body, `"code":"forbidden"`) {
			t.Fatalf("the Manager-wide refusal = %s", body)
		}
		denial := denialOfManagerWideAction(t, second)

		if n := count(t, second, "SELECT count(*) FROM management_audit WHERE action = ? AND detail LIKE ?", "deny", "%"+t0Cluster+"%"); n != 1 {
			t.Fatalf("audited cross-scope read denials = %d, want the refused read of %s", n, t0Cluster)
		}
		if n := count(t, second, "SELECT count(*) FROM management_audit WHERE action = ?", "deny"); n != 2 {
			t.Fatalf("audited denials = %d, want the refused read and the Manager-wide action", n)
		}
		if n := count(t, second, "SELECT count(*) FROM cluster WHERE name = ?", t0Cluster); n != 0 {
			t.Fatalf("clusters named %s in the second deployment = %d, want none", t0Cluster, n)
		}
		if n := count(t, second, "SELECT count(*) FROM operation"); n != 0 {
			t.Fatalf("operations in the second deployment = %d, want none", n)
		}
		if n := count(t, second, "SELECT count(*) FROM management_audit WHERE object_id = ?", operationID); n != 0 {
			t.Fatalf("the second deployment records %d rows about the operation of the first", n)
		}

		status, body = two.do(t, scoped, http.MethodGet, "/api/v1/clusters", nil, bearerHeader(scopedToken))
		if status != http.StatusOK {
			t.Fatalf("the clusters of the second deployment = %d (%s)", status, body)
		}
		if !strings.Contains(body, t0SecondHalf) || strings.Contains(body, t0Cluster) {
			t.Fatalf("the second deployment lists %s, want only %s", body, t0SecondHalf)
		}
		status, body = two.do(t, two.client, http.MethodGet, "/api/v1/clusters/"+t0SecondHalf+"/operations", nil, bearerHeader(twoToken))
		if status != http.StatusOK || strings.Contains(body, operationID) {
			t.Fatalf("the second deployment sees the work of the first: %d (%s)", status, body)
		}
		status, body = one.do(t, one.client, http.MethodGet, "/api/v1/clusters", nil, bearerHeader(oneToken))
		if status != http.StatusOK {
			t.Fatalf("the clusters of the first deployment = %d (%s)", status, body)
		}
		if !strings.Contains(body, t0Cluster) || strings.Contains(body, t0SecondHalf) {
			t.Fatalf("the first deployment lists %s, want only %s", body, t0Cluster)
		}

		firstChain, err := audit.Verify(context.Background(), first)
		if err != nil || !firstChain.Valid {
			t.Fatalf("the audit chain of the first deployment = %+v (%v)", firstChain, err)
		}
		secondChain, err := audit.Verify(context.Background(), second)
		if err != nil || !secondChain.Valid {
			t.Fatalf("the audit chain of the second deployment = %+v (%v)", secondChain, err)
		}
		if oneHeld.Holder == twoHeld.Holder {
			t.Fatal("both deployments report the same controller holder")
		}
		if n := count(t, first, "SELECT count(*) FROM controller_epoch"); n != 1 {
			t.Fatalf("the first deployment holds %d epochs, want 1", n)
		}
		if n := count(t, second, "SELECT count(*) FROM controller_epoch"); n != 1 {
			t.Fatalf("the second deployment holds %d epochs, want 1", n)
		}

		observed = append(observed,
			string(database.Engine)+": two deployments on separate management databases acted on "+t0Cluster+" and "+t0SecondHalf+" with no shared manager",
			string(database.Engine)+": the cross-scope read and the Manager-wide action were denied in the second deployment and audited in its own chain",
			string(database.Engine)+": each deployment listed only its own cluster and its own operations",
			string(database.Engine)+": both audit chains verified independently ("+itoa(int64(firstChain.Entries))+" and "+itoa(int64(secondChain.Entries))+" entries, Manager-wide refusal "+denial+")",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CaseTWOCL,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI, two management database processes per engine",
		FaultClass:         faultNone,
		Engines:            "postgres, mysql",
		WhatItProves:       "Two independent deployments with no shared Manager keep separate state: an action in one cluster succeeds only in its own deployment, a cross-scope read and a Manager-wide action in the other deployment are denied and audited in that deployment's chain, and each deployment lists only its own clusters, operations and audit entries.",
		WhatItDoesNotProve: "Physical isolation or multi-tenant management: both deployments run on the same workstation and the same host, no network boundary, no separate customer organization, no promotion between deployment contexts and no isolation of the underlying storage.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/TWO-CL ./tests/t0",
		Observed:           observed,
	})
}

func operationBody(key string) map[string]any {
	return map[string]any{
		"idempotency_key": key,
		"kind":            "restart",
		"plan": map[string]any{
			"steps": []any{map[string]any{
				"name": "start-datanode",
				"targets": []any{map[string]any{
					"ref":           "hdfs/" + t0HostName + "/datanode",
					"desired_state": "running",
					"probe":         "unit_active",
					"effect_class":  "observe_first",
				}},
			}},
		},
	}
}

func operationIDOf(t *testing.T, body string) string {
	t.Helper()

	marker := `"operation_id":"`
	index := strings.Index(body, marker)
	if index < 0 {
		t.Fatalf("the response carries no operation id: %s", body)
	}
	rest := body[index+len(marker):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		t.Fatalf("the response carries no operation id: %s", body)
	}
	return rest[:end]
}

func denialOfManagerWideAction(t *testing.T, db *store.DB) string {
	t.Helper()

	var detail string
	query := db.Rebind("SELECT detail FROM management_audit WHERE action = ? ORDER BY audit_id DESC LIMIT 1")
	if err := db.SQL().QueryRowContext(context.Background(), query, "deny").Scan(&detail); err != nil {
		t.Fatalf("read the denial detail: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(detail), &fields); err != nil {
		t.Fatalf("decode the denial detail %q: %v", detail, err)
	}
	code, _ := fields["code"].(string)
	scope, _ := fields["required_scope"].(string)
	if code == "" || scope == "" {
		t.Fatalf("the denial detail %q carries no code and required scope", detail)
	}
	return code + " on scope " + scope
}

func seedIdentity(t *testing.T, db *store.DB, username string) {
	t.Helper()

	hash, err := auth.HashPassword(t0Password)
	if err != nil {
		t.Fatalf("hash the seeded password: %v", err)
	}
	execute(t, db, "INSERT INTO identity (identity_id, username, password_hash, display_name) VALUES (?, ?, ?, ?)", "identity_"+username, username, hash, username)
}

func seedGrant(t *testing.T, db *store.DB, username string, scope string) {
	t.Helper()

	execute(t, db, "INSERT INTO identity_grant (identity_id, scope, verb, object) VALUES (?, ?, ?, ?)", "identity_"+username, scope, "*", "*")
}
