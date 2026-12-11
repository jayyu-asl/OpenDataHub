package seama_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const wrongPassword = "an entirely wrong password"

type defaultLog struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (l *defaultLog) Write(entry []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buffer.Write(entry)
}

func (l *defaultLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buffer.String()
}

var defaultLogMutex sync.Mutex

func recordDefaultLog(t *testing.T) *defaultLog {
	t.Helper()

	defaultLogMutex.Lock()
	recorded := &defaultLog{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(recorded, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previous)
		defaultLogMutex.Unlock()
	})
	return recorded
}

func TestNoSecretReachesTheAuditChainOrTheLog(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		log := recordDefaultLog(t)

		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		f.do(t, f.client, http.MethodPost, sessionPath, map[string]string{
			"username": managerUsername,
			"password": wrongPassword,
		}, nil)

		signed := signIn(t, f, managerUsername, managerPassword)
		csrfToken := field(t, signed, "csrf_token")
		sessionSecret := cookieSecret(t, signed)

		created := f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "automation"}, csrf(csrfToken))
		tokenID := field(t, created, "token_id")
		rawToken := field(t, created, "token")

		if response := f.call(t, http.MethodGet, auditPath, nil, nil); response.Status != http.StatusOK {
			t.Fatalf("verify status = %d (%s)", response.Status, response.Raw)
		}
		if response := f.call(t, http.MethodDelete, tokensPath+"/"+tokenID, nil, csrf(csrfToken)); response.Status != http.StatusOK {
			t.Fatalf("revoke status = %d (%s)", response.Status, response.Raw)
		}
		if response := f.call(t, http.MethodDelete, sessionPath, nil, csrf(csrfToken)); response.Status != http.StatusOK {
			t.Fatalf("sign-out status = %d (%s)", response.Status, response.Raw)
		}

		stored := auditText(t, db)
		secrets := map[string]string{
			"the password":           managerPassword,
			"the attempted password": wrongPassword,
			"the CSRF token":         csrfToken,
			"the session secret":     sessionSecret,
			"the bearer token":       rawToken,
		}
		for name, secret := range secrets {
			if secret == "" {
				t.Fatalf("%s is empty and proves nothing", name)
			}
			if strings.Contains(stored, secret) {
				t.Fatalf("the audit chain carries %s", name)
			}
			if strings.Contains(log.String(), secret) {
				t.Fatalf("the log carries %s", name)
			}
		}

		chain := auditChain(t, db)
		for _, action := range []string{"bootstrap", "deny", "sign_in", "authorize", "token_create", "token_revoke", "sign_out"} {
			if len(auditsWithAction(chain, action)) == 0 {
				t.Fatalf("the chain carries no %s row: %+v", action, chain)
			}
		}
		for _, row := range chain {
			if row.Actor == "" || row.Effective == "" || row.Scope == "" || row.ObjectID == "" {
				t.Fatalf("row = %+v, want a complete attribution", row)
			}
		}
		if row := requireLastAudit(t, chain, "sign_out"); row.Actor != managerUsername {
			t.Fatalf("sign_out row = %+v", row)
		}
	})
}

func TestDenialFailsClosedWhenTheAuditChainCannotBeAppended(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		log := recordDefaultLog(t)

		f := newFixture(t, db)
		bootstrapAdministrator(t, f)

		statement := "ALTER TABLE management_audit RENAME TO management_audit_offline"
		if db.Engine() == store.EngineMySQL {
			statement = "RENAME TABLE management_audit TO management_audit_offline"
		}
		execute(t, db, statement)

		response := f.do(t, f.guest, http.MethodGet, auditPath, nil, nil)
		requireRefusal(t, response, http.StatusUnauthorized, api.CodeUnauthorized)

		if !strings.Contains(log.String(), "cannot append the denial to the audit chain") {
			t.Fatalf("log = %q, want the append failure to be logged", log.String())
		}
	})
}

func auditText(t *testing.T, db *store.DB) string {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(),
		"SELECT actor, action, object_type, object_id, coalesce(prev_state, ''), coalesce(new_state, ''), coalesce(detail, '') FROM management_audit ORDER BY audit_id")
	if err != nil {
		t.Fatalf("read the audit chain: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var collected strings.Builder
	for rows.Next() {
		values := make([]string, 7)
		targets := make([]any, len(values))
		for index := range values {
			targets[index] = &values[index]
		}
		if err := rows.Scan(targets...); err != nil {
			t.Fatalf("read an audit row: %v", err)
		}
		for _, value := range values {
			collected.WriteString(value)
			collected.WriteByte('\n')
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the audit chain: %v", err)
	}
	if collected.Len() == 0 {
		t.Fatal("the audit chain is empty")
	}
	return collected.String()
}
