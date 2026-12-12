package seama_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/coveragetest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	auditToken   = "odh-audit-token"
	auditPath    = "/api/v1/audit/verify"
	planDigest   = "a3c8f6d2e4b50718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	planSnapshot = `{"steps":[{"name":"restart","targets":["host-a/datanode"]}]}`
)

type auditAuthorizer struct{}

func (auditAuthorizer) Authorize(_ context.Context, r *http.Request, op api.Operation) (api.Principal, error) {
	if r.Header.Get("Authorization") != "Bearer "+auditToken {
		return api.Principal{}, api.ErrUnauthorized
	}
	grant := api.Grant{Scope: "*", Verb: "read", Object: "audit"}
	if op.Grant != grant || !op.ManagerWide {
		return api.Principal{}, api.ErrForbidden
	}
	return api.Principal{
		Identity:  "auditor@example",
		Effective: "auditor@example",
		Method:    "bearer",
		Scope:     "*",
		Grants:    []api.Grant{grant},
	}, nil
}

type verificationBody struct {
	Valid    bool  `json:"valid"`
	Entries  int64 `json:"entries"`
	FirstGap *struct {
		Position int64  `json:"position"`
		Code     string `json:"code"`
	} `json:"first_gap"`
}

func approve(t *testing.T, db *store.DB, operationID string) {
	t.Helper()

	event := audit.Event{
		Actor:           "operator@example",
		Effective:       "administrator@example",
		Scope:           "cluster-a",
		Action:          "operation.approve",
		ObjectType:      "operation",
		ObjectID:        operationID,
		PrevState:       "approved",
		NewState:        "running",
		ControllerEpoch: 1,
		Detail:          map[string]any{"kind": "restart"},
		CorrelationID:   "correlation_" + operationID,
	}
	err := audit.Critical(context.Background(), db, event, func(ctx context.Context, tx *sql.Tx) error {
		query := store.Bind(db.Engine(), "INSERT INTO operation (operation_id, idempotency_key, kind, scope, plan_digest, plan_snapshot, state, requested_by, controller_epoch) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)")
		_, err := tx.ExecContext(ctx, query, operationID, "key_"+operationID, "restart", "cluster-a", planDigest, planSnapshot, "approved", "operator", 1)
		return err
	})
	if err != nil {
		t.Fatalf("approve %s: %v", operationID, err)
	}
}

func identifiers(t *testing.T, db *store.DB) []int64 {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(), "SELECT audit_id FROM management_audit ORDER BY audit_id")
	if err != nil {
		t.Fatalf("read the chain: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var found []int64
	for rows.Next() {
		var identifier int64
		if err := rows.Scan(&identifier); err != nil {
			t.Fatalf("read a chain row: %v", err)
		}
		found = append(found, identifier)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the chain: %v", err)
	}
	return found
}

func get(t *testing.T, server *httptest.Server, token string) (*http.Response, verificationBody) {
	t.Helper()

	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, server.URL+auditPath, nil)
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("request the audit verification: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	var body verificationBody
	if response.StatusCode == http.StatusOK {
		if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
			t.Fatalf("decode the verification: %v", err)
		}
	}
	return response, body
}

func repositoryRoot(t *testing.T) string {
	t.Helper()

	directory, err := os.Getwd()
	if err != nil {
		t.Fatalf("working directory: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			t.Fatal("no go.mod above the test directory")
		}
		directory = parent
	}
}

func build(t *testing.T, name string) string {
	t.Helper()

	binary := filepath.Join(t.TempDir(), name)
	arguments := append([]string{"build"}, coveragetest.BuildFlags()...)
	arguments = append(arguments, "-o", binary, "./cmd/"+name)
	command := exec.Command("go", arguments...)
	command.Dir = repositoryRoot(t)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, stderr.String())
	}
	return binary
}

func run(t *testing.T, binary string, args ...string) (int, string, string) {
	t.Helper()

	command := exec.Command(binary, args...)
	command.Env = coveragetest.Environment(t, os.Environ())
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	command.Stdout = stdout
	command.Stderr = stderr

	err := command.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("run %s: %v", binary, err)
	}
	return code, stdout.String(), stderr.String()
}

func TestAuditVerificationRouteIsAuthorizedAndReportsAGap(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		approve(t, db, "operation_1")
		approve(t, db, "operation_2")
		approve(t, db, "operation_3")

		server := httptest.NewServer(app.Registry(app.Dependencies{Store: db}).Handler(auditAuthorizer{}))
		defer server.Close()

		response, _ := get(t, server, "")
		if response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status without a token = %d, want 401", response.StatusCode)
		}

		response, body := get(t, server, auditToken)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", response.StatusCode)
		}
		if !body.Valid || body.Entries != 3 || body.FirstGap != nil {
			t.Fatalf("body = %+v, want three valid entries", body)
		}

		unarmed := httptest.NewServer(app.Registry(app.Dependencies{Store: db}).Handler(nil))
		defer unarmed.Close()

		response, _ = get(t, unarmed, auditToken)
		if response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status without an authorizer = %d, want 401", response.StatusCode)
		}

		entries := identifiers(t, db)
		if _, err := db.SQL().ExecContext(context.Background(), db.Rebind("DELETE FROM management_audit WHERE audit_id = ?"), entries[1]); err != nil {
			t.Fatalf("remove a chain row: %v", err)
		}

		response, body = get(t, server, auditToken)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("status with a broken chain = %d, want 200", response.StatusCode)
		}
		if body.Valid {
			t.Fatal("the chain verified after a row was removed")
		}
		if body.FirstGap == nil {
			t.Fatal("the body carries no first gap")
		}
		if body.FirstGap.Position != entries[2] || body.FirstGap.Code != audit.CodePrevHashMismatch {
			t.Fatalf("first gap = %+v, want position %d with %s", body.FirstGap, entries[2], audit.CodePrevHashMismatch)
		}
	})
}

func TestCliReportsTheAuditChain(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		approve(t, db, "operation_1")
		approve(t, db, "operation_2")

		server := httptest.NewServer(app.Registry(app.Dependencies{Store: db}).Handler(auditAuthorizer{}))
		defer server.Close()

		binary := build(t, "odh")

		code, stdout, stderr := run(t, binary, "verifyAuditChain", "--server", server.URL, "--token", auditToken, "--json")
		if code != 0 {
			t.Fatalf("exit = %d, stderr %s", code, stderr)
		}
		var body verificationBody
		if err := json.Unmarshal([]byte(stdout), &body); err != nil {
			t.Fatalf("output %q is not JSON: %v", stdout, err)
		}
		if !body.Valid || body.Entries != 2 || body.FirstGap != nil {
			t.Fatalf("body = %+v, want two valid entries", body)
		}

		entries := identifiers(t, db)
		if _, err := db.SQL().ExecContext(context.Background(), db.Rebind("DELETE FROM management_audit WHERE audit_id = ?"), entries[0]); err != nil {
			t.Fatalf("remove a chain row: %v", err)
		}

		code, stdout, stderr = run(t, binary, "verifyAuditChain", "--server", server.URL, "--token", auditToken, "--json")
		if code == 0 {
			t.Fatalf("exit = 0 after a row was removed, stdout %s", stdout)
		}
		if err := json.Unmarshal([]byte(stdout), &body); err != nil {
			t.Fatalf("output %q is not JSON: %v", stdout, err)
		}
		if body.Valid {
			t.Fatal("the printed verification is valid after a row was removed")
		}
		want := "the chain is invalid at position " + strconv.FormatInt(entries[1], 10) + " (" + audit.CodePrevHashMismatch + ")"
		if !bytes.Contains([]byte(stderr), []byte(want)) {
			t.Fatalf("stderr = %q, want it to carry %q", stderr, want)
		}
	})
}
