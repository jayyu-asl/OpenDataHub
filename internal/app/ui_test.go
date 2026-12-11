package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
	"github.com/jayyu-asl/OpenDataHub/internal/ui"
)

const (
	shellBasePath    = "/odh"
	shellIndexPath   = "/odh/"
	shellUsername    = "administrator@example"
	shellPassword    = "correct horse battery staple"
	shellSessionPath = "/api/v1/session"
	shellCatalogue   = "../../web/shell/i18n"
)

func newShell(t *testing.T, basePath string) *ui.Handler {
	t.Helper()

	shell, err := ui.New(basePath)
	if err != nil {
		t.Fatalf("build the shell handler: %v", err)
	}
	return shell
}

func shellConfigBody(t *testing.T, fixture hostFixture, dsn string, basePath string) string {
	t.Helper()

	return fmt.Sprintf("listen: %q\nbase_path: %q\nstate_dir: %q\ndatabase:\n  dsn: %q\nhost_contract:\n  path: %q\nauth:\n  cookie_secure: false\n%s",
		freeAddress(t), basePath, fixture.stateDir, dsn, fixture.manifestPath, identitySections(fixture))
}

type exchange struct {
	status int
	body   string
	header http.Header
}

func (e exchange) envelope(t *testing.T) (string, map[string]any) {
	t.Helper()

	var decoded struct {
		Error struct {
			Code   string         `json:"code"`
			Params map[string]any `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(e.body), &decoded); err != nil {
		t.Fatalf("decode the envelope %q: %v", e.body, err)
	}
	return decoded.Error.Code, decoded.Error.Params
}

func (e exchange) field(t *testing.T, name string) string {
	t.Helper()

	var decoded map[string]any
	if err := json.Unmarshal([]byte(e.body), &decoded); err != nil {
		t.Fatalf("decode the response %q: %v", e.body, err)
	}
	value, ok := decoded[name].(string)
	if !ok {
		t.Fatalf("the response carries no string %q: %s", name, e.body)
	}
	return value
}

func request(t *testing.T, client *http.Client, method string, url string, payload any, headers map[string]string) exchange {
	t.Helper()

	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("encode the request: %v", err)
		}
		body = bytes.NewReader(encoded)
	}

	built, err := http.NewRequestWithContext(context.Background(), method, url, body)
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	if payload != nil {
		built.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		built.Header.Set(name, value)
	}

	response, err := client.Do(built)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read the response: %v", err)
	}
	return exchange{status: response.StatusCode, body: string(raw), header: response.Header}
}

func browser(t *testing.T) *http.Client {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create a cookie jar: %v", err)
	}
	return &http.Client{Jar: jar, Timeout: 30 * time.Second}
}

func TestMountedShellKeepsEveryManagementRouteAuthorized(t *testing.T) {
	registry := app.Registry(app.Dependencies{UI: newShell(t, "/")})
	server := httptestServer(registry.Handler(nil), t)

	health := request(t, http.DefaultClient, http.MethodGet, server+"/healthz", nil, nil)
	if health.status != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", health.status)
	}

	version := request(t, http.DefaultClient, http.MethodGet, server+"/api/v1/version", nil, nil)
	if version.status != http.StatusOK {
		t.Fatalf("version status = %d, want 200", version.status)
	}

	absent := request(t, http.DefaultClient, http.MethodGet, server+"/api/v1/absent", nil, nil)
	if absent.status != http.StatusNotFound {
		t.Fatalf("absent status = %d, want 404", absent.status)
	}
	if code, _ := absent.envelope(t); code != "not_found" {
		t.Fatalf("absent code = %q, want the API envelope", code)
	}

	index := request(t, http.DefaultClient, http.MethodGet, server+"/", nil, nil)
	if index.status != http.StatusOK {
		t.Fatalf("shell status = %d, want 200", index.status)
	}
	if contentType := index.header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/html") {
		t.Fatalf("shell content type = %q", contentType)
	}

	for _, path := range []string{shellSessionPath, "/api/v1/tokens", "/api/v1/audit/verify"} {
		got := request(t, http.DefaultClient, http.MethodGet, server+path, nil, nil)
		if got.status != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401 with the shell mounted", path, got.status)
		}
		if code, _ := got.envelope(t); code != "unauthorized" {
			t.Fatalf("%s code = %q, want unauthorized", path, code)
		}
	}

	signIn := request(t, http.DefaultClient, http.MethodPost, server+shellSessionPath, map[string]string{
		"username": "operator",
		"password": "a long enough secret",
	}, nil)
	if signIn.status != http.StatusServiceUnavailable {
		t.Fatalf("sign-in status = %d, want 503 without an auth service", signIn.status)
	}
}

func TestShellServesTheAPIAndTheSessionContractAtTheEdge(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		configPath := writeConfig(t, shellConfigBody(t, fixture, database.DSN, shellBasePath))

		running := startManager(t, configPath)
		waitForHealth(t, running)

		index := request(t, http.DefaultClient, http.MethodGet, running.address+shellIndexPath, nil, nil)
		if index.status != http.StatusOK {
			t.Fatalf("shell status = %d, want 200 (%s)", index.status, index.body)
		}
		if policy := index.header.Get("Content-Security-Policy"); policy != "default-src 'self'" {
			t.Fatalf("content security policy = %q", policy)
		}
		for _, expected := range []string{`action="/api/v1/session"`, `href="app.css"`, `src="app.js"`} {
			if !strings.Contains(index.body, expected) {
				t.Fatalf("the served shell carries no %s:\n%s", expected, index.body)
			}
		}

		root := request(t, http.DefaultClient, http.MethodGet, running.address+"/", nil, nil)
		if root.status != http.StatusOK {
			t.Fatalf("root status = %d, want the base path after the redirect", root.status)
		}
		if !strings.Contains(root.body, `action="/api/v1/session"`) {
			t.Fatalf("the root did not land on the shell:\n%s", root.body)
		}

		script := request(t, http.DefaultClient, http.MethodGet, running.address+shellBasePath+"/app.js", nil, nil)
		if script.status != http.StatusOK {
			t.Fatalf("script status = %d, want 200", script.status)
		}
		for _, expected := range []string{`"/api/v1/session"`, `"X-CSRF-Token"`, `"DELETE"`, `"session_locked"`, `"csrf_invalid"`} {
			if !strings.Contains(script.body, expected) {
				t.Fatalf("the served script carries no %s:\n%s", expected, script.body)
			}
		}

		db := database.Open(t)
		issued, err := auth.IssueBootstrapToken(context.Background(), db, time.Minute)
		if err != nil {
			t.Fatalf("issue the bootstrap token: %v", err)
		}
		bootstrap := request(t, http.DefaultClient, http.MethodPost, running.address+"/api/v1/bootstrap", map[string]string{
			"token":    issued.Token,
			"username": shellUsername,
			"password": shellPassword,
		}, nil)
		if bootstrap.status != http.StatusCreated {
			t.Fatalf("bootstrap status = %d (%s)", bootstrap.status, bootstrap.body)
		}

		client := browser(t)
		signedIn := request(t, client, http.MethodPost, running.address+shellSessionPath, map[string]string{
			"username": shellUsername,
			"password": shellPassword,
		}, nil)
		if signedIn.status != http.StatusCreated {
			t.Fatalf("sign-in status = %d (%s)", signedIn.status, signedIn.body)
		}
		csrfToken := signedIn.field(t, "csrf_token")
		if csrfToken == "" {
			t.Fatal("sign-in carried no CSRF token")
		}

		withoutToken := request(t, client, http.MethodDelete, running.address+shellSessionPath, nil, nil)
		if withoutToken.status != http.StatusForbidden {
			t.Fatalf("sign-out without the CSRF header status = %d, want 403 (%s)", withoutToken.status, withoutToken.body)
		}
		if code, _ := withoutToken.envelope(t); code != "csrf_invalid" {
			t.Fatalf("code = %q, want csrf_invalid", code)
		}

		stillIn := request(t, client, http.MethodGet, running.address+shellSessionPath, nil, nil)
		if stillIn.status != http.StatusOK {
			t.Fatalf("session status = %d after the CSRF refusal (%s)", stillIn.status, stillIn.body)
		}
		if identity := stillIn.field(t, "identity"); identity != shellUsername {
			t.Fatalf("identity = %q, want %q", identity, shellUsername)
		}

		expireSessions(t, db)
		locked := request(t, client, http.MethodGet, running.address+shellSessionPath, nil, nil)
		if locked.status != http.StatusUnauthorized {
			t.Fatalf("locked session status = %d, want 401 (%s)", locked.status, locked.body)
		}
		if code, _ := locked.envelope(t); code != "session_locked" {
			t.Fatalf("code = %q, want session_locked", code)
		}

		again := request(t, client, http.MethodPost, running.address+shellSessionPath, map[string]string{
			"username": shellUsername,
			"password": shellPassword,
		}, nil)
		if again.status != http.StatusCreated {
			t.Fatalf("second sign-in status = %d (%s)", again.status, again.body)
		}
		signOut := request(t, client, http.MethodDelete, running.address+shellSessionPath, nil, map[string]string{
			"X-CSRF-Token": again.field(t, "csrf_token"),
		})
		if signOut.status != http.StatusOK {
			t.Fatalf("sign-out with the CSRF header status = %d, want 200 (%s)", signOut.status, signOut.body)
		}

		requireCatalogueCode(t, "en", "session_locked")
		requireCatalogueCode(t, "en", "csrf_invalid")
		requireCatalogueCode(t, "zh", "session_locked")
		requireCatalogueCode(t, "zh", "csrf_invalid")
	})
}

func expireSessions(t *testing.T, db *store.DB) {
	t.Helper()

	query := db.Rebind("UPDATE session SET idle_expires_at = ?")
	past := time.Now().UTC().Add(-2 * time.Minute)
	if _, err := db.SQL().ExecContext(context.Background(), query, past); err != nil {
		t.Fatalf("expire the sessions: %v", err)
	}
}

func requireCatalogueCode(t *testing.T, language string, code string) {
	t.Helper()

	body, err := os.ReadFile(filepath.Join(shellCatalogue, language+".json"))
	if err != nil {
		t.Fatalf("read the %s catalogue: %v", language, err)
	}
	entries := map[string]string{}
	if err := json.Unmarshal(body, &entries); err != nil {
		t.Fatalf("decode the %s catalogue: %v", language, err)
	}
	if entries[code] == "" {
		t.Fatalf("the %s catalogue carries no copy for %q: the shell cannot render that code", language, code)
	}
}
