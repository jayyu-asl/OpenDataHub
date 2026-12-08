package seama_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	managerUsername = "administrator@example"
	managerPassword = "correct horse battery staple"
	readerPassword  = "another long enough secret"
	sessionPath     = "/api/v1/session"
	tokensPath      = "/api/v1/tokens"
	bootstrapPath   = "/api/v1/bootstrap"
	probePath       = "/api/v1/clusters/{scope}/probe"
	clusterA        = "cluster-a"
	clusterB        = "cluster-b"
)

type probeBody struct {
	Scope string `json:"scope"`
}

func registerClusterProbe(registry *api.Registry) {
	registry.Add(api.Operation{
		ID:         "getClusterProbe",
		Method:     http.MethodGet,
		Path:       probePath,
		Summary:    "Read a probe for one Managed Cluster",
		Tags:       []string{"probe"},
		Grant:      api.Grant{Verb: "read", Object: "probe"},
		ScopeParam: "scope",
		ScopeIn:    api.ScopeInPath,
		Response:   probeBody{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			principal, ok := api.PrincipalFrom(r.Context())
			if !ok {
				api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, probeBody{Scope: principal.Scope})
		},
	})
}

func bothDatabases(t *testing.T, fn func(t *testing.T, db *store.DB, dsn string)) {
	t.Helper()

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		db := database.Open(t)
		if err := store.Migrate(context.Background(), db); err != nil {
			t.Fatalf("migrate the %s database: %v", database.Engine, err)
		}
		fn(t, db, database.DSN)
	})
}

type apiResponse struct {
	Status int
	Body   map[string]any
	Raw    string
	Header http.Header
}

type holdingEpoch struct{}

func (holdingEpoch) Holds() bool { return true }

func (holdingEpoch) Value() int64 { return 1 }

type fixture struct {
	db       *store.DB
	service  *auth.Service
	server   *httptest.Server
	client   *http.Client
	guest    *http.Client
	attempts *attempt.Manager
}

func declaredDerivation(t *testing.T) privilege.Derivation {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the declared role manifest: %v", err)
	}
	return privilege.NewDerivation(manifest)
}

func newFixture(t *testing.T, db *store.DB) *fixture {
	t.Helper()

	service, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           holdingEpoch{},
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}

	inventoryService, err := inventory.New(inventory.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}

	registry := app.Registry(app.Dependencies{Store: db, Auth: service, Inventory: inventoryService, Definitions: pinnedDefinitionService(t, nil)})
	registerClusterProbe(registry)

	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t)}
}

func newClient(t *testing.T) *http.Client {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create a cookie jar: %v", err)
	}
	return &http.Client{Jar: jar, Timeout: 30 * time.Second}
}

func (f *fixture) do(t *testing.T, client *http.Client, method string, path string, payload any, headers map[string]string) apiResponse {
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
	request.Header.Set("Accept", "application/json")
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read the response: %v", err)
	}
	result := apiResponse{Status: response.StatusCode, Raw: string(raw), Header: response.Header}
	var decoded map[string]any
	if json.Unmarshal(raw, &decoded) == nil {
		result.Body = decoded
	}
	return result
}

func (f *fixture) call(t *testing.T, method string, path string, payload any, headers map[string]string) apiResponse {
	t.Helper()
	return f.do(t, f.client, method, path, payload, headers)
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func csrf(token string) map[string]string {
	return map[string]string{auth.CSRFTokenHeader: token}
}

func field(t *testing.T, response apiResponse, name string) string {
	t.Helper()

	value, ok := response.Body[name].(string)
	if !ok {
		t.Fatalf("%s carries no string %q: %s", response.Raw, name, response.Raw)
	}
	return value
}

func refusal(t *testing.T, response apiResponse) (string, map[string]any) {
	t.Helper()

	envelope, ok := response.Body["error"].(map[string]any)
	if !ok {
		t.Fatalf("response %q carries no error envelope", response.Raw)
	}
	code, _ := envelope["code"].(string)
	params, _ := envelope["params"].(map[string]any)
	return code, params
}

func requireRefusal(t *testing.T, response apiResponse, status int, code string) {
	t.Helper()

	if response.Status != status {
		t.Fatalf("status = %d, want %d (%s)", response.Status, status, response.Raw)
	}
	got, _ := refusal(t, response)
	if got != code {
		t.Fatalf("code = %q, want %q (%s)", got, code, response.Raw)
	}
}

func bootstrapAdministrator(t *testing.T, f *fixture) string {
	t.Helper()

	issued, err := auth.IssueBootstrapToken(context.Background(), f.db, time.Minute)
	if err != nil {
		t.Fatalf("issue the bootstrap token: %v", err)
	}

	response := f.do(t, f.guest, http.MethodPost, bootstrapPath, map[string]string{
		"token":    issued.Token,
		"username": managerUsername,
		"password": managerPassword,
	}, nil)
	if response.Status != http.StatusCreated {
		t.Fatalf("bootstrap status = %d (%s)", response.Status, response.Raw)
	}
	return field(t, response, "identity")
}

func signIn(t *testing.T, f *fixture, username string, password string) apiResponse {
	t.Helper()

	response := f.do(t, f.client, http.MethodPost, sessionPath, map[string]string{
		"username": username,
		"password": password,
	}, nil)
	if response.Status != http.StatusCreated {
		t.Fatalf("sign-in status = %d (%s)", response.Status, response.Raw)
	}
	return response
}

func cookieSecret(t *testing.T, response apiResponse) string {
	t.Helper()

	for _, cookie := range response.Header.Values("Set-Cookie") {
		parsed := (&http.Request{Header: http.Header{"Cookie": []string{cookie}}}).Cookies()
		for _, item := range parsed {
			if item.Name == auth.CookieName {
				return item.Value
			}
		}
	}
	t.Fatalf("the response carries no %s cookie: %v", auth.CookieName, response.Header.Values("Set-Cookie"))
	return ""
}

func sessionIDOf(secret string) string {
	digest := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(digest[:])
}

func seedIdentity(t *testing.T, db *store.DB, username string, password string) string {
	t.Helper()

	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hash the seeded password: %v", err)
	}
	identityID := randomID(t)

	query := store.Bind(db.Engine(), "INSERT INTO identity (identity_id, username, password_hash, display_name) VALUES (?, ?, ?, ?)")
	execute(t, db, query, identityID, username, hash, username)
	return identityID
}

func seedGrant(t *testing.T, db *store.DB, identityID string, scope string, verb string, object string) {
	t.Helper()

	query := store.Bind(db.Engine(), "INSERT INTO identity_grant (identity_id, scope, verb, object) VALUES (?, ?, ?, ?)")
	execute(t, db, query, identityID, scope, verb, object)
}

func randomID(t *testing.T) string {
	t.Helper()

	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		t.Fatalf("draw an identifier: %v", err)
	}
	return hex.EncodeToString(buffer)
}

func execute(t *testing.T, db *store.DB, query string, arguments ...any) sql.Result {
	t.Helper()

	result, err := db.SQL().ExecContext(context.Background(), db.Rebind(query), arguments...)
	if err != nil {
		t.Fatalf("execute %q: %v", query, err)
	}
	return result
}

func count(t *testing.T, db *store.DB, query string, arguments ...any) int {
	t.Helper()

	var found int
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query), arguments...).Scan(&found); err != nil {
		t.Fatalf("count with %q: %v", query, err)
	}
	return found
}

type auditRow struct {
	Identifier int64
	Actor      string
	Effective  string
	Scope      string
	Action     string
	ObjectType string
	ObjectID   string
	Detail     map[string]any
}

func auditChain(t *testing.T, db *store.DB) []auditRow {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(), "SELECT audit_id, actor, action, object_type, object_id, detail FROM management_audit ORDER BY audit_id")
	if err != nil {
		t.Fatalf("read the audit chain: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var chain []auditRow
	for rows.Next() {
		var row auditRow
		var detail sql.NullString
		if err := rows.Scan(&row.Identifier, &row.Actor, &row.Action, &row.ObjectType, &row.ObjectID, &detail); err != nil {
			t.Fatalf("read an audit row: %v", err)
		}
		row.Detail = map[string]any{}
		if detail.Valid {
			if err := json.Unmarshal([]byte(detail.String), &row.Detail); err != nil {
				t.Fatalf("decode the audit detail: %v", err)
			}
		}
		row.Effective, _ = row.Detail["effective"].(string)
		row.Scope, _ = row.Detail["scope"].(string)
		chain = append(chain, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the audit chain: %v", err)
	}
	return chain
}

func auditsWithAction(chain []auditRow, action string) []auditRow {
	var found []auditRow
	for _, row := range chain {
		if row.Action == action {
			found = append(found, row)
		}
	}
	return found
}

func requireLastAudit(t *testing.T, chain []auditRow, action string) auditRow {
	t.Helper()

	found := auditsWithAction(chain, action)
	if len(found) == 0 {
		t.Fatalf("the chain carries no %s row: %+v", action, chain)
	}
	return found[len(found)-1]
}

func firstOtherThanDenial(chain []auditRow) (auditRow, bool) {
	for _, row := range chain {
		if row.Action != "deny" {
			return row, true
		}
	}
	return auditRow{}, false
}

func writeManagerConfig(t *testing.T, dsn string) string {
	t.Helper()

	stateDir := t.TempDir()
	body := fmt.Sprintf("listen: \"127.0.0.1:18443\"\nstate_dir: %q\ndatabase:\n  dsn: %q\nkeystore:\n  path: %q\ncontroller:\n  dns_name: \"controller.example.test\"\nagent:\n  listen: \"127.0.0.1:19443\"\n",
		stateDir, dsn, filepath.Join(stateDir, "controller.age"))
	path := filepath.Join(t.TempDir(), "odh.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write the manager config: %v", err)
	}
	return path
}

func detailText(t *testing.T, row auditRow) string {
	t.Helper()

	encoded, err := json.Marshal(row.Detail)
	if err != nil {
		t.Fatalf("encode the audit detail: %v", err)
	}
	return string(encoded)
}

func readIdle(t *testing.T, db *store.DB, sessionID string) time.Time {
	t.Helper()

	query := store.Bind(db.Engine(), "SELECT idle_expires_at FROM session WHERE session_id = ?")
	var idle time.Time
	if err := db.SQL().QueryRowContext(context.Background(), query, sessionID).Scan(&idle); err != nil {
		t.Fatalf("read the idle expiry: %v", err)
	}
	return idle.UTC()
}

func expireIdle(t *testing.T, db *store.DB, sessionID string) {
	t.Helper()

	past := time.Now().UTC().Add(-2 * time.Minute)
	query := store.Bind(db.Engine(), "UPDATE session SET idle_expires_at = ? WHERE session_id = ?")
	execute(t, db, query, past, sessionID)
}

func expireSession(t *testing.T, db *store.DB, sessionID string) {
	t.Helper()

	past := time.Now().UTC().Add(-2 * time.Minute)
	query := store.Bind(db.Engine(), "UPDATE session SET idle_expires_at = ?, absolute_expires_at = ? WHERE session_id = ?")
	execute(t, db, query, past, past, sessionID)
}
