package app_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func TestRegistryWithoutAServiceDeniesEveryManagementRoute(t *testing.T) {
	server := httptestServer(app.Registry(app.Dependencies{}).Handler(nil), t)

	status, body := get(t, server+"/api/v1/session")
	if status != http.StatusUnauthorized {
		t.Fatalf("session status = %d, want 401 without an authorizer", status)
	}
	if !strings.Contains(body, `"code":"unauthorized"`) {
		t.Fatalf("session body = %s", body)
	}

	status, body = get(t, server+"/api/v1/tokens")
	if status != http.StatusUnauthorized {
		t.Fatalf("tokens status = %d, want 401 without an authorizer", status)
	}

	status, body = get(t, server+"/api/v1/audit/verify")
	if status != http.StatusUnauthorized {
		t.Fatalf("audit status = %d, want 401 without an authorizer", status)
	}

	response, err := http.Post(server+"/api/v1/session", "application/json", strings.NewReader(`{"username":"operator","password":"a long enough secret"}`))
	if err != nil {
		t.Fatalf("post the sign-in: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("sign-in status = %d, want 503 without an auth service", response.StatusCode)
	}
}

func TestRunServesTheRealAuthorizer(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		configPath := writeConfig(t, configBody(fixture, database.DSN))

		running := startManager(t, configPath)
		waitForHealth(t, running.address)

		status, body := get(t, running.address+"/api/v1/audit/verify")
		if status != http.StatusConflict {
			t.Fatalf("audit status = %d, want 409 before the first administrator exists", status)
		}
		if !strings.Contains(body, `"code":"bootstrap_required"`) {
			t.Fatalf("audit body = %s", body)
		}

		status, body = get(t, running.address+"/api/v1/version")
		if status != http.StatusOK {
			t.Fatalf("version status = %d, body %s", status, body)
		}
	})
}
