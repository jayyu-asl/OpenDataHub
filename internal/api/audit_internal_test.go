package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
)

func TestAuditVerificationIsManagerWideAndRefusedWithoutAnAuthorizer(t *testing.T) {
	registry := NewRegistry()
	RegisterAudit(registry, AuditDeps{Verify: func(context.Context) (audit.Result, error) {
		return audit.Result{Valid: true, Entries: 4}, nil
	}})

	operations := registry.operations()
	if len(operations) != 1 {
		t.Fatalf("operations = %d, want 1", len(operations))
	}
	operation := operations[0]
	if operation.ID != "verifyAuditChain" {
		t.Fatalf("id = %q, want verifyAuditChain", operation.ID)
	}
	if operation.Method != http.MethodGet || operation.Path != "/api/v1/audit/verify" {
		t.Fatalf("route = %s %s", operation.Method, operation.Path)
	}
	if operation.Public {
		t.Fatal("the audit route is public")
	}
	if !operation.ManagerWide {
		t.Fatal("the audit route is not manager wide")
	}
	if operation.Grant != (Grant{Scope: "*", Verb: "read", Object: "audit"}) {
		t.Fatalf("grant = %+v", operation.Grant)
	}
	if len(operation.Tags) != 1 || operation.Tags[0] != "audit" {
		t.Fatalf("tags = %v, want audit", operation.Tags)
	}

	recorder := httptest.NewRecorder()
	registry.Handler(nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/audit/verify", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
}
