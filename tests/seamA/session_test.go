package seama_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func TestSignInIssuesACookieSessionWithCSRF(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		refused := f.do(t, f.client, http.MethodPost, sessionPath, map[string]string{
			"username": managerUsername,
			"password": "the wrong password entirely",
		}, nil)
		requireRefusal(t, refused, http.StatusUnauthorized, api.CodeUnauthorized)

		chain := auditChain(t, db)
		denial := requireLastAudit(t, chain, "deny")
		if denial.Actor != managerUsername || denial.Detail["attempt"] != "sign_in" {
			t.Fatalf("sign-in denial = %+v, want it attributed to the attempt", denial)
		}

		signed := signIn(t, f, managerUsername, managerPassword)
		secret := cookieSecret(t, signed)
		csrfToken := field(t, signed, "csrf_token")
		if csrfToken == "" {
			t.Fatal("sign-in returned no CSRF token")
		}
		if field(t, signed, "identity") != managerUsername {
			t.Fatalf("identity = %q", signed.Body["identity"])
		}
		for _, name := range []string{"idle_expires_at", "absolute_expires_at"} {
			if _, ok := signed.Body[name].(string); !ok {
				t.Fatalf("%s = %v, want a timestamp", name, signed.Body[name])
			}
		}

		cookie := signed.Header.Get("Set-Cookie")
		for _, attribute := range []string{auth.CookieName + "=" + secret, "HttpOnly", "SameSite=Lax", "Path=/"} {
			if !strings.Contains(cookie, attribute) {
				t.Fatalf("Set-Cookie = %q, want it to carry %q", cookie, attribute)
			}
		}
		if strings.Contains(cookie, "Secure") {
			t.Fatalf("Set-Cookie = %q, want no Secure attribute while auth.cookie_secure is false", cookie)
		}

		sessionID := sessionIDOf(secret)
		if count(t, db, "SELECT count(*) FROM session WHERE session_id = ?", sessionID) != 1 {
			t.Fatal("the session row is not keyed by the SHA-256 of the raw secret")
		}
		if count(t, db, "SELECT count(*) FROM session WHERE session_id = ?", secret) != 0 {
			t.Fatal("the raw session secret was stored")
		}
		if count(t, db, "SELECT count(*) FROM session WHERE csrf_hash = ?", csrfToken) != 0 {
			t.Fatal("the raw CSRF token was stored")
		}

		view := f.call(t, http.MethodGet, sessionPath, nil, nil)
		if view.Status != http.StatusOK {
			t.Fatalf("session status = %d (%s)", view.Status, view.Raw)
		}
		if field(t, view, "identity") != managerUsername || field(t, view, "method") != "cookie" {
			t.Fatalf("session view = %s", view.Raw)
		}
		grants, ok := view.Body["grants"].([]any)
		if !ok || len(grants) != 1 {
			t.Fatalf("grants = %v, want the wildcard grant", view.Body["grants"])
		}
		grant, _ := grants[0].(map[string]any)
		if grant["scope"] != "*" || grant["verb"] != "*" || grant["object"] != "*" {
			t.Fatalf("grant = %v", grant)
		}
		if view.Body["idle_expires_at"] == nil || view.Body["absolute_expires_at"] == nil {
			t.Fatalf("session view carries no lifetimes: %s", view.Raw)
		}

		signedIn := requireLastAudit(t, auditChain(t, db), "sign_in")
		if signedIn.Actor != managerUsername || signedIn.Effective != managerUsername {
			t.Fatalf("sign_in row = %+v", signedIn)
		}
		if strings.Contains(detailText(t, signedIn), managerPassword) {
			t.Fatal("the audit detail carries the password")
		}
	})
}

func TestCookieSessionRequiresCSRFForStateChangingRequests(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)
		csrfToken := field(t, signIn(t, f, managerUsername, managerPassword), "csrf_token")

		missing := f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "automation"}, nil)
		requireRefusal(t, missing, http.StatusForbidden, api.CodeCSRFInvalid)

		wrong := f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "automation"}, csrf("not-the-token"))
		requireRefusal(t, wrong, http.StatusForbidden, api.CodeCSRFInvalid)

		denial := requireLastAudit(t, auditChain(t, db), "deny")
		if denial.Detail["code"] != api.CodeCSRFInvalid || denial.ObjectID != "createToken" {
			t.Fatalf("CSRF denial = %+v, want the createToken route", denial)
		}
		if denial.Actor != managerUsername {
			t.Fatalf("CSRF denial actor = %q, want the signed-in identity", denial.Actor)
		}

		created := f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "automation"}, csrf(csrfToken))
		if created.Status != http.StatusCreated {
			t.Fatalf("create status = %d (%s)", created.Status, created.Raw)
		}
		tokenID := field(t, created, "token_id")
		rawToken := field(t, created, "token")

		revoked := f.call(t, http.MethodDelete, tokensPath+"/"+tokenID, nil, nil)
		requireRefusal(t, revoked, http.StatusForbidden, api.CodeCSRFInvalid)

		withBearer := f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "from-a-token"}, bearer(rawToken))
		if withBearer.Status != http.StatusCreated {
			t.Fatalf("bearer create status = %d (%s), want a bearer request to need no CSRF", withBearer.Status, withBearer.Raw)
		}

		read := f.call(t, http.MethodGet, sessionPath, nil, nil)
		if read.Status != http.StatusOK {
			t.Fatalf("safe request status = %d, want no CSRF on a read", read.Status)
		}
	})
}

func TestSessionIdleLockAbsoluteExpiryAndSignOut(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		secret := cookieSecret(t, signIn(t, f, managerUsername, managerPassword))
		sessionID := sessionIDOf(secret)

		before := readIdle(t, db, sessionID)
		if response := f.call(t, http.MethodGet, sessionPath, nil, nil); response.Status != http.StatusOK {
			t.Fatalf("first request status = %d (%s)", response.Status, response.Raw)
		}
		if after := readIdle(t, db, sessionID); !after.After(before) {
			t.Fatalf("idle expiry = %v, want it to slide past the previous %v", after, before)
		}

		expireIdle(t, db, sessionID)
		locked := f.call(t, http.MethodGet, sessionPath, nil, nil)
		requireRefusal(t, locked, http.StatusUnauthorized, api.CodeSessionLocked)
		if denial := requireLastAudit(t, auditChain(t, db), "deny"); denial.Detail["code"] != api.CodeSessionLocked {
			t.Fatalf("denial = %+v, want the idle lock", denial.Detail)
		}

		expireSession(t, db, sessionID)
		expired := f.call(t, http.MethodGet, sessionPath, nil, nil)
		requireRefusal(t, expired, http.StatusUnauthorized, api.CodeSessionExpired)
		if denial := requireLastAudit(t, auditChain(t, db), "deny"); denial.Detail["code"] != api.CodeSessionExpired {
			t.Fatalf("denial = %+v, want the absolute expiry", denial.Detail)
		}

		signed := signIn(t, f, managerUsername, managerPassword)
		second := cookieSecret(t, signed)
		if second == secret {
			t.Fatal("the second sign-in reused the first session secret")
		}
		signOut := f.call(t, http.MethodDelete, sessionPath, nil, csrf(field(t, signed, "csrf_token")))
		if signOut.Status != http.StatusOK {
			t.Fatalf("sign-out status = %d (%s)", signOut.Status, signOut.Raw)
		}
		if revoked, _ := signOut.Body["revoked"].(bool); !revoked {
			t.Fatalf("sign-out body = %s", signOut.Raw)
		}
		if count(t, db, "SELECT count(*) FROM session WHERE session_id = ? AND revoked_at IS NOT NULL", sessionIDOf(second)) != 1 {
			t.Fatal("sign-out did not revoke the session row")
		}

		replay := f.do(t, newClient(t), http.MethodGet, sessionPath, nil, map[string]string{
			"Cookie": auth.CookieName + "=" + second,
		})
		requireRefusal(t, replay, http.StatusUnauthorized, api.CodeTokenRevoked)

		cleared := f.call(t, http.MethodGet, sessionPath, nil, nil)
		requireRefusal(t, cleared, http.StatusUnauthorized, api.CodeUnauthorized)

		if row := requireLastAudit(t, auditChain(t, db), "sign_out"); row.Actor != managerUsername {
			t.Fatalf("sign_out row = %+v", row)
		}
	})
}

func TestDisabledIdentityIsRefused(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		identityID := seedIdentity(t, db, "reader@example", readerPassword)
		seedGrant(t, db, identityID, clusterA, "read", "probe")

		signIn(t, f, "reader@example", readerPassword)
		if response := f.call(t, http.MethodGet, probePathOf(clusterA), nil, nil); response.Status != http.StatusOK {
			t.Fatalf("probe status = %d (%s)", response.Status, response.Raw)
		}

		execute(t, db, "UPDATE identity SET disabled_at = CURRENT_TIMESTAMP(6) WHERE identity_id = ?", identityID)

		refused := f.call(t, http.MethodGet, probePathOf(clusterA), nil, nil)
		requireRefusal(t, refused, http.StatusForbidden, api.CodeForbidden)
		if denial := requireLastAudit(t, auditChain(t, db), "deny"); denial.Detail["code"] != api.CodeForbidden {
			t.Fatalf("denial = %+v, want the disabled identity refusal", denial.Detail)
		}

		rejected := f.do(t, newClient(t), http.MethodPost, sessionPath, map[string]string{
			"username": "reader@example",
			"password": readerPassword,
		}, nil)
		requireRefusal(t, rejected, http.StatusUnauthorized, api.CodeUnauthorized)
	})
}

func TestCookieSecureFollowsTheConfiguration(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		service, err := auth.New(auth.Options{
			DB:              db,
			SessionIdle:     30 * time.Second,
			SessionAbsolute: 2 * time.Minute,
			BootstrapTTL:    time.Minute,
			CookieSecure:    true,
		})
		if err != nil {
			t.Fatalf("build the auth service: %v", err)
		}
		secure := httptest.NewServer(app.Registry(app.Dependencies{Store: db, Auth: service}).Handler(service))
		defer secure.Close()

		body := strings.NewReader(`{"username":"` + managerUsername + `","password":"` + managerPassword + `"}`)
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, secure.URL+sessionPath, body)
		if err != nil {
			t.Fatalf("build the request: %v", err)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := secure.Client().Do(request)
		if err != nil {
			t.Fatalf("sign in: %v", err)
		}
		defer func() { _ = response.Body.Close() }()

		if response.StatusCode != http.StatusCreated {
			t.Fatalf("status = %d, want 201", response.StatusCode)
		}
		if cookie := response.Header.Get("Set-Cookie"); !strings.Contains(cookie, "Secure") {
			t.Fatalf("Set-Cookie = %q, want the Secure attribute", cookie)
		}
	})
}

func probePathOf(scope string) string {
	return "/api/v1/clusters/" + scope + "/probe"
}
