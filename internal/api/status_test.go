package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

func statusRegistry(t *testing.T, ready func(context.Context) error) *api.Registry {
	t.Helper()

	registry := api.NewRegistry()
	api.RegisterStatus(registry, api.StatusDeps{
		Version: version.Info{Version: "1.2.3", Commit: "abc1234", Date: "2026-01-02T03:04:05Z"},
		Ready:   ready,
	})
	return registry
}

func TestHealthIsPublicAndReportsLive(t *testing.T) {
	registry := statusRegistry(t, func(context.Context) error { return errors.New("database is down") })

	recorder := serve(t, registry, api.DenyAll, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}

	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("body = %v", body)
	}
}

func TestVersionIsPublicAndReportsTheBuild(t *testing.T) {
	registry := statusRegistry(t, func(context.Context) error { return nil })

	recorder := serve(t, registry, api.DenyAll, httptest.NewRequest(http.MethodGet, "/api/v1/version", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}

	var body version.Info
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body != (version.Info{Version: "1.2.3", Commit: "abc1234", Date: "2026-01-02T03:04:05Z"}) {
		t.Fatalf("body = %+v", body)
	}
}

func TestReadinessReportsReadyWhenTheDatabaseAnswers(t *testing.T) {
	registry := statusRegistry(t, func(context.Context) error { return nil })

	recorder := serve(t, registry, api.DenyAll, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}

	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("body = %v", body)
	}
}

func TestReadinessReportsUnreadyWithStableParams(t *testing.T) {
	registry := statusRegistry(t, func(context.Context) error { return errors.New("connection refused") })

	recorder := serve(t, registry, api.DenyAll, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}

	var body struct {
		Error struct {
			Code     string            `json:"code"`
			Severity string            `json:"severity"`
			Params   map[string]string `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != api.CodeUnavailable {
		t.Fatalf("code = %q, want %q", body.Error.Code, api.CodeUnavailable)
	}
	if body.Error.Severity != api.SeverityError {
		t.Fatalf("severity = %q", body.Error.Severity)
	}
	if body.Error.Params["component"] != "database" {
		t.Fatalf("params = %v", body.Error.Params)
	}
	if body.Error.Params["reason"] != api.ReasonDatabaseUnreachable {
		t.Fatalf("params = %v", body.Error.Params)
	}
}
