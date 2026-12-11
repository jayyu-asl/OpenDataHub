package seama_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func TestBootstrapMakesTheFirstAdministratorAndIsAuditedFirst(t *testing.T) {
	bothDatabases(t, func(t *testing.T, db *store.DB, dsn string) {
		t.Setenv(config.EnvDatabaseDSN, "")
		f := newFixture(t, db)

		binary := build(t, "odh")
		configPath := writeManagerConfig(t, dsn)

		code, stdout, stderr := run(t, binary, "admin", "bootstrap", "--config", configPath)
		if code != 0 {
			t.Fatalf("exit = %d, stderr %s", code, stderr)
		}
		stale := printedToken(t, stdout)
		if !strings.Contains(stdout, "expires_at: ") {
			t.Fatalf("stdout = %q, want the token and its expiry", stdout)
		}

		code, stdout, stderr = run(t, binary, "admin", "bootstrap", "--config", configPath)
		if code != 0 {
			t.Fatalf("second exit = %d, stderr %s", code, stderr)
		}
		token := printedToken(t, stdout)
		if token == stale {
			t.Fatal("two bootstrap runs printed the same token")
		}

		before := f.do(t, f.guest, http.MethodGet, auditPath, nil, nil)
		requireRefusal(t, before, http.StatusConflict, api.CodeBootstrapRequired)
		before = f.do(t, f.guest, http.MethodGet, sessionPath, nil, nil)
		requireRefusal(t, before, http.StatusConflict, api.CodeBootstrapRequired)
		before = f.do(t, f.guest, http.MethodGet, tokensPath, nil, nil)
		requireRefusal(t, before, http.StatusConflict, api.CodeBootstrapRequired)
		before = f.do(t, f.guest, http.MethodGet, probePathOf(clusterA), nil, nil)
		requireRefusal(t, before, http.StatusConflict, api.CodeBootstrapRequired)
		before = f.do(t, f.guest, http.MethodPost, sessionPath, map[string]string{
			"username": managerUsername, "password": managerPassword,
		}, nil)
		requireRefusal(t, before, http.StatusUnauthorized, api.CodeUnauthorized)

		previous := f.do(t, f.guest, http.MethodPost, bootstrapPath, map[string]string{
			"token":    stale,
			"username": managerUsername,
			"password": managerPassword,
		}, nil)
		requireRefusal(t, previous, http.StatusUnauthorized, api.CodeUnauthorized)
		if count(t, db, "SELECT count(*) FROM identity") != 0 {
			t.Fatal("the invalidated bootstrap token created an identity")
		}

		created := f.do(t, f.guest, http.MethodPost, bootstrapPath, map[string]string{
			"token":    token,
			"username": managerUsername,
			"password": managerPassword,
		}, nil)
		if created.Status != http.StatusCreated {
			t.Fatalf("bootstrap status = %d (%s)", created.Status, created.Raw)
		}
		identityID := field(t, created, "identity")
		if count(t, db, "SELECT count(*) FROM identity") != 1 {
			t.Fatal("bootstrap did not create exactly one identity")
		}
		if count(t, db, "SELECT count(*) FROM identity_grant WHERE identity_id = ? AND scope = '*' AND verb = '*' AND object = '*'", identityID) != 1 {
			t.Fatal("bootstrap did not grant the administrator Manager-wide authority")
		}

		chain := auditChain(t, db)
		first, ok := firstOtherThanDenial(chain)
		if !ok {
			t.Fatalf("the chain carries no non-denial row: %+v", chain)
		}
		if first.Action != "bootstrap" {
			t.Fatalf("the first non-denial action = %q, want bootstrap", first.Action)
		}
		if first.ObjectID != identityID || first.ObjectType != "identity" {
			t.Fatalf("bootstrap row = %+v, want the created identity %s", first, identityID)
		}
		if first.Actor != managerUsername || first.Effective != managerUsername {
			t.Fatalf("bootstrap row actor = %q/%q", first.Actor, first.Effective)
		}
		if first.Scope != "*" {
			t.Fatalf("bootstrap row scope = %q, want *", first.Scope)
		}

		var anonymous, attributed bool
		for _, denial := range auditsWithAction(chain, "deny") {
			if denial.Identifier >= first.Identifier {
				continue
			}
			if denial.ObjectID == "" || denial.Scope == "" || denial.Detail["code"] == nil {
				t.Fatalf("pre-bootstrap denial = %+v, want an object, a scope and a code", denial)
			}
			switch denial.Actor {
			case "anonymous":
				if denial.ObjectType != "route" {
					t.Fatalf("route denial object type = %q, want route", denial.ObjectType)
				}
				if denial.Detail["code"] != api.CodeBootstrapRequired {
					t.Fatalf("anonymous denial code = %v, want %s", denial.Detail["code"], api.CodeBootstrapRequired)
				}
				anonymous = true
			case managerUsername:
				if denial.ObjectType != "identity" {
					t.Fatalf("attempt denial object type = %q, want identity", denial.ObjectType)
				}
				attributed = true
			default:
				t.Fatalf("pre-bootstrap denial actor = %q", denial.Actor)
			}
		}
		if !anonymous {
			t.Fatal("the bootstrap_required refusals were not audited as an anonymous denial")
		}
		if !attributed {
			t.Fatal("the refused sign-in was not audited against the attempted identity")
		}

		again := f.do(t, f.guest, http.MethodPost, bootstrapPath, map[string]string{
			"token":    token,
			"username": "second@example",
			"password": managerPassword,
		}, nil)
		requireRefusal(t, again, http.StatusConflict, api.CodeConflict)
		if _, params := refusal(t, again); params["reason"] != "bootstrap_completed" {
			t.Fatalf("params = %v, want reason=bootstrap_completed", params)
		}
		if count(t, db, "SELECT count(*) FROM identity") != 1 {
			t.Fatal("a second bootstrap created an identity")
		}

		unanchored := f.do(t, f.guest, http.MethodGet, auditPath, nil, nil)
		requireRefusal(t, unanchored, http.StatusUnauthorized, api.CodeUnauthorized)

		signIn(t, f, managerUsername, managerPassword)
		verified := f.call(t, http.MethodGet, auditPath, nil, nil)
		if verified.Status != http.StatusOK {
			t.Fatalf("verify status = %d (%s)", verified.Status, verified.Raw)
		}
		if valid, _ := verified.Body["valid"].(bool); !valid {
			t.Fatalf("the chain did not verify: %s", verified.Raw)
		}
	})
}

func TestBootstrapRefusesBadTokensAndPasswordsWithoutCreatingAnIdentity(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)

		issued, err := auth.IssueBootstrapToken(context.Background(), db, time.Minute)
		if err != nil {
			t.Fatalf("issue the bootstrap token: %v", err)
		}

		cases := []struct {
			name     string
			payload  map[string]string
			status   int
			code     string
			fieldKey string
		}{
			{
				name:     "unknown token",
				payload:  map[string]string{"token": "not-a-token", "username": managerUsername, "password": managerPassword},
				status:   http.StatusUnauthorized,
				code:     api.CodeUnauthorized,
				fieldKey: "token",
			},
			{
				name:     "short password",
				payload:  map[string]string{"token": issued.Token, "username": managerUsername, "password": "short"},
				status:   http.StatusBadRequest,
				code:     api.CodeInvalidRequest,
				fieldKey: "password",
			},
			{
				name:     "empty username",
				payload:  map[string]string{"token": issued.Token, "username": "  ", "password": managerPassword},
				status:   http.StatusBadRequest,
				code:     api.CodeInvalidRequest,
				fieldKey: "username",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				response := f.do(t, f.guest, http.MethodPost, bootstrapPath, tc.payload, nil)
				requireRefusal(t, response, tc.status, tc.code)
				if _, params := refusal(t, response); params["field"] != tc.fieldKey {
					t.Fatalf("params = %v, want field=%s", params, tc.fieldKey)
				}
				if count(t, db, "SELECT count(*) FROM identity") != 0 {
					t.Fatal("a refused bootstrap created an identity")
				}
			})
		}

		expired, err := auth.IssueBootstrapToken(context.Background(), db, time.Minute)
		if err != nil {
			t.Fatalf("issue the expired bootstrap token: %v", err)
		}
		past := time.Now().UTC().Add(-time.Hour)
		execute(t, db, store.Bind(db.Engine(), "UPDATE bootstrap_token SET created_at = ?, expires_at = ? WHERE used_at IS NULL"), past.Add(-time.Hour), past)

		response := f.do(t, f.guest, http.MethodPost, bootstrapPath, map[string]string{
			"token": expired.Token, "username": managerUsername, "password": managerPassword,
		}, nil)
		requireRefusal(t, response, http.StatusUnauthorized, api.CodeUnauthorized)
		if count(t, db, "SELECT count(*) FROM identity") != 0 {
			t.Fatal("an expired bootstrap token created an identity")
		}

		fresh, err := auth.IssueBootstrapToken(context.Background(), db, time.Minute)
		if err != nil {
			t.Fatalf("issue a fresh bootstrap token: %v", err)
		}
		if response := f.do(t, f.guest, http.MethodPost, bootstrapPath, map[string]string{
			"token": expired.Token, "username": managerUsername, "password": managerPassword,
		}, nil); response.Status != http.StatusUnauthorized {
			t.Fatalf("an invalidated bootstrap token was accepted: %s", response.Raw)
		}

		created := f.do(t, f.guest, http.MethodPost, bootstrapPath, map[string]string{
			"token": fresh.Token, "username": managerUsername, "password": managerPassword,
		}, nil)
		if created.Status != http.StatusCreated {
			t.Fatalf("bootstrap status = %d (%s)", created.Status, created.Raw)
		}

		execute(t, db, "DELETE FROM identity_grant")
		execute(t, db, "DELETE FROM identity")

		replayed := f.do(t, f.guest, http.MethodPost, bootstrapPath, map[string]string{
			"token": fresh.Token, "username": managerUsername, "password": managerPassword,
		}, nil)
		requireRefusal(t, replayed, http.StatusUnauthorized, api.CodeUnauthorized)
		if count(t, db, "SELECT count(*) FROM identity") != 0 {
			t.Fatal("a used bootstrap token created an identity")
		}
	})
}

func TestBootstrapRefusalIsAuditedAgainstTheAttemptedIdentity(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)

		response := f.do(t, f.guest, http.MethodPost, bootstrapPath, map[string]string{
			"token": "absent", "username": managerUsername, "password": managerPassword,
		}, nil)
		requireRefusal(t, response, http.StatusUnauthorized, api.CodeUnauthorized)

		chain := auditChain(t, db)
		if len(chain) != 1 {
			t.Fatalf("chain = %+v, want exactly one denial row", chain)
		}
		row := chain[0]
		if row.Action != "deny" || row.Actor != managerUsername || row.Effective != managerUsername {
			t.Fatalf("row = %+v, want a denial attributed to the attempted identity", row)
		}
		if row.Detail["attempt"] != "bootstrap" || row.Detail["code"] != api.CodeUnauthorized {
			t.Fatalf("detail = %v, want attempt=bootstrap and the refusal code", row.Detail)
		}
	})
}

func printedToken(t *testing.T, stdout string) string {
	t.Helper()

	for _, line := range strings.Split(stdout, "\n") {
		if value, found := strings.CutPrefix(strings.TrimSpace(line), "token: "); found && value != "" {
			return value
		}
	}
	t.Fatalf("the bootstrap output carries no token: %q", stdout)
	return ""
}
