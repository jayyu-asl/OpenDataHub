package seama_test

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/cli"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func TestClusterGrantActsOnlyInItsOwnScope(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		readerID := seedIdentity(t, db, "reader@example", readerPassword)
		seedGrant(t, db, readerID, clusterA, "read", "probe")

		signIn(t, f, "reader@example", readerPassword)

		own := f.call(t, http.MethodGet, probePathOf(clusterA), nil, nil)
		if own.Status != http.StatusOK {
			t.Fatalf("status in %s = %d (%s)", clusterA, own.Status, own.Raw)
		}
		if field(t, own, "scope") != clusterA {
			t.Fatalf("scope = %q, want %s", own.Body["scope"], clusterA)
		}

		foreign := f.call(t, http.MethodGet, probePathOf(clusterB), nil, nil)
		requireRefusal(t, foreign, http.StatusForbidden, api.CodeForbidden)

		denial := requireLastAudit(t, auditChain(t, db), "deny")
		if denial.Actor != "reader@example" || denial.Effective != "reader@example" {
			t.Fatalf("denial = %+v, want the attempted identity", denial)
		}
		if denial.Scope != clusterB {
			t.Fatalf("denial scope = %q, want the requested scope %s", denial.Scope, clusterB)
		}
		if denial.ObjectType != "route" || denial.ObjectID != "getClusterProbe" {
			t.Fatalf("denial route = %q/%q", denial.ObjectType, denial.ObjectID)
		}
		if denial.Detail["code"] != api.CodeForbidden {
			t.Fatalf("denial code = %v", denial.Detail["code"])
		}
		if denial.Detail["required_scope"] != clusterB || denial.Detail["required_verb"] != "read" || denial.Detail["required_object"] != "probe" {
			t.Fatalf("denial detail = %v, want the required grant", denial.Detail)
		}

		wide := f.call(t, http.MethodGet, auditPath, nil, nil)
		requireRefusal(t, wide, http.StatusForbidden, api.CodeForbidden)
		if denial := requireLastAudit(t, auditChain(t, db), "deny"); denial.Scope != "*" || denial.Detail["required_scope"] != "*" {
			t.Fatalf("Manager-wide denial = %+v, want the cross-cluster scope", denial)
		}
	})
}

func TestManagerWideGrantRecordsTheCrossClusterImpact(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		wideID := seedIdentity(t, db, "wide@example", readerPassword)
		seedGrant(t, db, wideID, "*", "read", "probe")
		scopedID := seedIdentity(t, db, "scoped@example", readerPassword)
		seedGrant(t, db, scopedID, clusterA, "read", "probe")

		wide := signedInClient(t, f, "wide@example", readerPassword)
		for _, scope := range []string{clusterA, clusterB} {
			response := f.do(t, wide, http.MethodGet, probePathOf(scope), nil, nil)
			if response.Status != http.StatusOK {
				t.Fatalf("status in %s = %d (%s), want the wildcard grant to allow it", scope, response.Status, response.Raw)
			}
		}

		scoped := signedInClient(t, f, "scoped@example", readerPassword)
		requireRefusal(t, f.do(t, scoped, http.MethodGet, auditPath, nil, nil), http.StatusForbidden, api.CodeForbidden)

		admin := signedInClient(t, f, managerUsername, managerPassword)
		verified := f.do(t, admin, http.MethodGet, auditPath, nil, nil)
		if verified.Status != http.StatusOK {
			t.Fatalf("Manager-wide status = %d (%s)", verified.Status, verified.Raw)
		}

		recorded := requireLastAudit(t, auditChain(t, db), "authorize")
		if recorded.Actor != managerUsername || recorded.Scope != "*" {
			t.Fatalf("authorize row = %+v, want the Manager-wide administrator", recorded)
		}
		if recorded.ObjectID != "verifyAuditChain" || recorded.ObjectType != "route" {
			t.Fatalf("authorize row route = %q/%q", recorded.ObjectType, recorded.ObjectID)
		}
		if impact, ok := recorded.Detail["cross_cluster_impact"].(bool); !ok || !impact {
			t.Fatalf("detail = %v, want cross_cluster_impact=true", recorded.Detail)
		}
		if recorded.Detail["verb"] != "read" || recorded.Detail["object"] != "audit" {
			t.Fatalf("detail = %v, want the Manager-wide grant", recorded.Detail)
		}
	})
}

func TestCliIsNotAQuieterPath(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		readerID := seedIdentity(t, db, "reader@example", readerPassword)
		seedGrant(t, db, readerID, clusterA, "read", "probe")
		scopedToken := mintToken(t, f, "reader@example", readerPassword, "cli-reader")

		admin := signIn(t, f, managerUsername, managerPassword)
		wideToken := field(t, f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "cli-admin"}, csrf(field(t, admin, "csrf_token"))), "token")

		binary := build(t, "odh")

		code, stdout, stderr := run(t, binary, "verifyAuditChain", "--server", f.server.URL, "--token", scopedToken, "--json")
		if code == 0 {
			t.Fatalf("the CLI verified the chain with a cluster-scoped token: %s", stdout)
		}
		if !strings.Contains(stdout, `"code":"forbidden"`) {
			t.Fatalf("stdout = %q, want the stable refusal code", stdout)
		}
		if !strings.Contains(stderr, strconv.Itoa(http.StatusForbidden)) {
			t.Fatalf("stderr = %q, want the refusal status", stderr)
		}

		code, stdout, stderr = run(t, binary, "verifyAuditChain", "--server", f.server.URL, "--token", wideToken, "--json")
		if code != 0 {
			t.Fatalf("the CLI could not verify the chain with a wildcard token: %d, stderr %s", code, stderr)
		}
		if !strings.Contains(stdout, `"valid":true`) {
			t.Fatalf("stdout = %q, want the verification", stdout)
		}

		if count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'deny'") < 1 {
			t.Fatal("the cross-scope refusal was not audited")
		}
	})
}

func TestCliClusterCommandUsesTheSameGrantDecision(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		readerID := seedIdentity(t, db, "reader@example", readerPassword)
		seedGrant(t, db, readerID, clusterA, "read", "probe")
		scopedToken := mintToken(t, f, "reader@example", readerPassword, "cli-reader")

		registry := app.Registry(app.Dependencies{Store: db, Auth: f.service})
		registerClusterProbe(registry)
		document, err := registry.Spec()
		if err != nil {
			t.Fatalf("generate the document: %v", err)
		}

		command, err := cli.New(document)
		if err != nil {
			t.Fatalf("build the command tree: %v", err)
		}
		command.SetOut(io.Discard)
		command.SetErr(io.Discard)

		invoke := func(scope string) error {
			command.SetArgs([]string{"getClusterProbe", "--server", f.server.URL, "--token", scopedToken, "--scope", scope, "--json"})
			return command.Execute()
		}

		if err := invoke(clusterA); err != nil {
			t.Fatalf("the CLI was refused in its own cluster: %v", err)
		}
		if err := invoke(clusterB); err == nil {
			t.Fatalf("the CLI reached %s with a %s grant", clusterB, clusterA)
		}
	})
}

func signedInClient(t *testing.T, f *fixture, username string, password string) *http.Client {
	t.Helper()

	client := newClient(t)
	response := f.do(t, client, http.MethodPost, sessionPath, map[string]string{
		"username": username,
		"password": password,
	}, nil)
	if response.Status != http.StatusCreated {
		t.Fatalf("sign-in status = %d (%s)", response.Status, response.Raw)
	}
	return client
}

func mintToken(t *testing.T, f *fixture, username string, password string, name string) string {
	t.Helper()

	client := newClient(t)
	signed := f.do(t, client, http.MethodPost, sessionPath, map[string]string{
		"username": username,
		"password": password,
	}, nil)
	if signed.Status != http.StatusCreated {
		t.Fatalf("sign-in status = %d (%s)", signed.Status, signed.Raw)
	}

	headers := map[string]string{auth.CSRFTokenHeader: field(t, signed, "csrf_token")}
	created := f.do(t, client, http.MethodPost, tokensPath, map[string]string{"name": name}, headers)
	if created.Status != http.StatusCreated {
		t.Fatalf("create token status = %d (%s)", created.Status, created.Raw)
	}
	return field(t, created, "token")
}
