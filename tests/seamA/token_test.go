package seama_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func TestBearerTokenLifecycle(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)
		csrfToken := field(t, signIn(t, f, managerUsername, managerPassword), "csrf_token")

		created := f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "automation"}, csrf(csrfToken))
		if created.Status != http.StatusCreated {
			t.Fatalf("create status = %d (%s)", created.Status, created.Raw)
		}
		tokenID := field(t, created, "token_id")
		rawToken := field(t, created, "token")
		if field(t, created, "name") != "automation" {
			t.Fatalf("name = %v", created.Body["name"])
		}
		if field(t, created, "created_at") == "" {
			t.Fatal("the created token carries no created_at")
		}
		if count(t, db, "SELECT count(*) FROM bearer_token WHERE token_hash = ?", rawToken) != 0 {
			t.Fatal("the raw bearer token was stored")
		}
		if count(t, db, "SELECT count(*) FROM bearer_token WHERE token_hash = ?", sessionIDOf(rawToken)) != 1 {
			t.Fatal("the token row is not keyed by the SHA-256 of the raw token")
		}
		if count(t, db, "SELECT count(*) FROM bearer_token WHERE last_used_at IS NOT NULL") != 0 {
			t.Fatal("an unused token already carries a last_used_at")
		}

		anonymous := f.do(t, newClient(t), http.MethodGet, sessionPath, nil, bearer(rawToken))
		if anonymous.Status != http.StatusOK {
			t.Fatalf("token status = %d (%s)", anonymous.Status, anonymous.Raw)
		}
		if field(t, anonymous, "method") != "bearer" || field(t, anonymous, "identity") != managerUsername {
			t.Fatalf("token session view = %s", anonymous.Raw)
		}
		if count(t, db, "SELECT count(*) FROM bearer_token WHERE token_id = ? AND last_used_at IS NOT NULL", tokenID) != 1 {
			t.Fatal("the token use was not recorded")
		}

		listed := f.do(t, newClient(t), http.MethodGet, tokensPath, nil, bearer(rawToken))
		if listed.Status != http.StatusOK {
			t.Fatalf("list status = %d (%s)", listed.Status, listed.Raw)
		}
		if strings.Contains(listed.Raw, rawToken) || strings.Contains(listed.Raw, sessionIDOf(rawToken)) {
			t.Fatalf("the token list carries a secret: %s", listed.Raw)
		}
		items, ok := listed.Body["tokens"].([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("tokens = %v, want one entry", listed.Body["tokens"])
		}
		item, _ := items[0].(map[string]any)
		if item["token_id"] != tokenID || item["name"] != "automation" {
			t.Fatalf("listed token = %v", item)
		}
		if item["last_used_at"] == nil {
			t.Fatalf("listed token carries no last_used_at: %v", item)
		}
		if item["revoked_at"] != nil {
			t.Fatalf("listed token carries a revoked_at: %v", item)
		}
		for key := range item {
			if key != "token_id" && key != "name" && key != "created_at" && key != "last_used_at" && key != "revoked_at" {
				t.Fatalf("the token list carries the extra key %q", key)
			}
		}

		revoked := f.do(t, newClient(t), http.MethodDelete, tokensPath+"/"+tokenID, nil, bearer(rawToken))
		if revoked.Status != http.StatusOK {
			t.Fatalf("revoke status = %d (%s)", revoked.Status, revoked.Raw)
		}

		refused := f.do(t, newClient(t), http.MethodGet, sessionPath, nil, bearer(rawToken))
		requireRefusal(t, refused, http.StatusUnauthorized, api.CodeTokenRevoked)
		if denial := requireLastAudit(t, auditChain(t, db), "deny"); denial.Detail["code"] != api.CodeTokenRevoked {
			t.Fatalf("denial = %+v, want the revoked token refusal", denial.Detail)
		}

		chain := auditChain(t, db)
		if created := requireLastAudit(t, chain, "token_create"); created.ObjectID != tokenID || created.Actor != managerUsername {
			t.Fatalf("token_create row = %+v", created)
		}
		if revokedRow := requireLastAudit(t, chain, "token_revoke"); revokedRow.ObjectID != tokenID || revokedRow.Actor != managerUsername {
			t.Fatalf("token_revoke row = %+v", revokedRow)
		}
	})
}

func TestBearerTokenBelongsToItsIdentity(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		readerID := seedIdentity(t, db, "reader@example", readerPassword)
		seedGrant(t, db, readerID, clusterA, "read", "probe")

		admin := signIn(t, f, managerUsername, managerPassword)
		adminToken := field(t, f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "admin"}, csrf(field(t, admin, "csrf_token"))), "token")

		reader := f.do(t, newClient(t), http.MethodPost, sessionPath, map[string]string{
			"username": "reader@example", "password": readerPassword,
		}, nil)
		if reader.Status != http.StatusCreated {
			t.Fatalf("reader sign-in status = %d (%s)", reader.Status, reader.Raw)
		}
		readerCookie := cookieSecret(t, reader)
		readerCSRF := field(t, reader, "csrf_token")
		headers := map[string]string{"Cookie": auth.CookieName + "=" + readerCookie, auth.CSRFTokenHeader: readerCSRF}

		own := f.do(t, newClient(t), http.MethodPost, tokensPath, map[string]string{"name": "reader"}, headers)
		if own.Status != http.StatusCreated {
			t.Fatalf("reader token status = %d (%s)", own.Status, own.Raw)
		}
		readerTokenID := field(t, own, "token_id")

		foreign := f.do(t, newClient(t), http.MethodDelete, tokensPath+"/"+readerTokenID, nil, bearer(adminToken))
		requireRefusal(t, foreign, http.StatusNotFound, api.CodeNotFound)
		if count(t, db, "SELECT count(*) FROM bearer_token WHERE token_id = ? AND revoked_at IS NULL", readerTokenID) != 1 {
			t.Fatal("another identity revoked the token")
		}

		if response := f.do(t, newClient(t), http.MethodDelete, tokensPath+"/"+readerTokenID, nil, bearer(field(t, own, "token"))); response.Status != http.StatusOK {
			t.Fatalf("owner revoke status = %d (%s)", response.Status, response.Raw)
		}
	})
}

func TestTokenCreationRefusesAnEmptyName(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)
		csrfToken := field(t, signIn(t, f, managerUsername, managerPassword), "csrf_token")

		response := f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "   "}, csrf(csrfToken))
		requireRefusal(t, response, http.StatusBadRequest, api.CodeInvalidRequest)
		if _, params := refusal(t, response); params["field"] != "name" {
			t.Fatalf("params = %v, want field=name", params)
		}
		if count(t, db, "SELECT count(*) FROM bearer_token") != 0 {
			t.Fatal("an unnamed token was created")
		}
	})
}
