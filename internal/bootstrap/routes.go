package bootstrap

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
)

const (
	maxBodyBytes    = 1 << 20
	objectBootstrap = "host_bootstrap"
)

type CreateBootstrapRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
}

type RunBootstrapRequest struct {
	OperationID string `json:"operation_id"`
}

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "createHostBootstrap",
		Success:    http.StatusCreated,
		Method:     http.MethodPost,
		Path:       "/api/v1/clusters/{cluster}/hosts/{host}/bootstrap",
		Summary:    "Submit the approved bootstrap operation that prepares one inventory host and enrolls its Agent",
		Tags:       []string{"bootstrap"},
		Grant:      api.Grant{Verb: "write", Object: objectBootstrap},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    CreateBootstrapRequest{},
		Response:   operation.Operation{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request CreateBootstrapRequest
			if !decode(w, r, &request) {
				return
			}
			submitted, err := service.Submit(r.Context(), SubmitInput{
				Cluster:        r.PathValue("cluster"),
				HostID:         r.PathValue("host"),
				IdempotencyKey: request.IdempotencyKey,
				Actor:          principal.Identity,
				Effective:      principal.Effective,
				CorrelationID:  r.Header.Get(api.RequestIDHeader),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusCreated, submitted)
		},
	})

	registry.Add(api.Operation{
		ID:         "runHostBootstrap",
		Method:     http.MethodPost,
		Path:       "/api/v1/clusters/{cluster}/hosts/{host}/bootstrap/execution",
		Summary:    "Execute the approved bootstrap operation of one inventory host over the verified SSH route",
		Tags:       []string{"bootstrap"},
		Grant:      api.Grant{Verb: "write", Object: objectBootstrap},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    RunBootstrapRequest{},
		Response:   RunReport{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request RunBootstrapRequest
			if !decode(w, r, &request) {
				return
			}
			report, err := service.Run(r.Context(), RunInput{
				Cluster:       r.PathValue("cluster"),
				HostID:        r.PathValue("host"),
				OperationID:   request.OperationID,
				Actor:         principal.Identity,
				Effective:     principal.Effective,
				CorrelationID: r.Header.Get(api.RequestIDHeader),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, report)
		},
	})
}

func unavailable(w http.ResponseWriter, r *http.Request) {
	api.Fail(w, r, http.StatusServiceUnavailable, api.CodeUnavailable, map[string]string{
		"component": api.ComponentDatabase,
		"reason":    api.ReasonDatabaseUnreachable,
	})
}

func principalOf(w http.ResponseWriter, r *http.Request) (api.Principal, bool) {
	principal, ok := api.PrincipalFrom(r.Context())
	if !ok {
		api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
		return api.Principal{}, false
	}
	return principal, true
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err := decoder.Decode(target); err != nil {
		api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": "body"})
		return false
	}
	return true
}

func refuse(w http.ResponseWriter, r *http.Request, err error) {
	if api.FailDenial(w, r, err) {
		return
	}
	slog.Error("bootstrap: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}
