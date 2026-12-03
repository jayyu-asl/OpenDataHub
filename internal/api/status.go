package api

import (
	"context"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

const (
	ComponentDatabase         = "database"
	ReasonDatabaseUnreachable = "database_unreachable"
)

type HealthResponse struct {
	Status string `json:"status"`
}

type ReadinessResponse struct {
	Status string `json:"status"`
}

type StatusDeps struct {
	Version version.Info
	Ready   func(context.Context) error
}

func RegisterStatus(r *Registry, deps StatusDeps) {
	r.Add(Operation{
		ID:       "getHealth",
		Method:   http.MethodGet,
		Path:     "/healthz",
		Summary:  "Report whether the Manager process is alive",
		Tags:     []string{"status"},
		Public:   true,
		Response: HealthResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, r, http.StatusOK, HealthResponse{Status: "ok"})
		},
	})

	r.Add(Operation{
		ID:       "getReadiness",
		Method:   http.MethodGet,
		Path:     "/readyz",
		Summary:  "Report whether the Manager can reach everything it serves from",
		Tags:     []string{"status"},
		Public:   true,
		Response: ReadinessResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if deps.Ready != nil {
				if err := deps.Ready(r.Context()); err != nil {
					Fail(w, r, http.StatusServiceUnavailable, CodeUnavailable, map[string]string{
						"component": ComponentDatabase,
						"reason":    ReasonDatabaseUnreachable,
					})
					return
				}
			}
			WriteJSON(w, r, http.StatusOK, ReadinessResponse{Status: "ok"})
		},
	})

	r.Add(Operation{
		ID:       "getVersion",
		Method:   http.MethodGet,
		Path:     "/api/v1/version",
		Summary:  "Report the running Manager version",
		Tags:     []string{"status"},
		Public:   true,
		Response: version.Info{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, r, http.StatusOK, deps.Version)
		},
	})
}
