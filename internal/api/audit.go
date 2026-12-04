package api

import (
	"context"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
)

type AuditDeps struct {
	Verify func(context.Context) (audit.Result, error)
}

func RegisterAudit(r *Registry, deps AuditDeps) {
	r.Add(Operation{
		ID:          "verifyAuditChain",
		Method:      http.MethodGet,
		Path:        "/api/v1/audit/verify",
		Summary:     "Verify the management audit hash chain",
		Tags:        []string{"audit"},
		Grant:       Grant{Scope: ManagerScope, Verb: "read", Object: "audit"},
		ManagerWide: true,
		Response:    audit.Result{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if deps.Verify == nil {
				Fail(w, r, http.StatusServiceUnavailable, CodeUnavailable, map[string]string{
					"component": ComponentDatabase,
					"reason":    ReasonDatabaseUnreachable,
				})
				return
			}
			result, err := deps.Verify(r.Context())
			if err != nil {
				Fail(w, r, http.StatusInternalServerError, CodeInternal, nil)
				return
			}
			WriteJSON(w, r, http.StatusOK, result)
		},
	})
}
