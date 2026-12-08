package component

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
)

const (
	componentsPath = "/api/v1/clusters/{cluster}/hosts/{host}/components/{service}/roles/{role}/instances/{instance}/operations"
	statePath      = "/api/v1/clusters/{cluster}/hosts/{host}/components/{service}/roles/{role}/instances/{instance}/state"
	commandPath    = componentsPath + "/{operation_id}/command"
	executionsPath = componentsPath + "/{operation_id}/execution"
	componentPath  = componentsPath + "/{operation_id}"

	clusterParameter = "cluster"
	operationIDField = "operation_id"
	idempotencyField = "idempotency_key"
	operationField   = "operation"
	maxBodyBytes     = 1 << 20
)

type SubmitRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
	Operation      string `json:"operation"`
	Action         string `json:"action"`
}

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "submitComponentOperation",
		Method:     http.MethodPost,
		Path:       componentsPath,
		Summary:    "Submit the approved operation that drives one Service Role Instance through the adapter of its definition",
		Tags:       []string{"component"},
		Grant:      api.Grant{Verb: "write", Object: objectComponentOperation},
		Mutating:   true,
		ScopeParam: clusterParameter,
		ScopeIn:    api.ScopeInPath,
		Request:    SubmitRequest{},
		Response:   Record{},
		Success:    http.StatusAccepted,
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request SubmitRequest
			if !decode(w, r, &request) {
				return
			}
			submitted, err := service.Submit(r.Context(), SubmitInput{
				Locator:        locatorOf(r),
				IdempotencyKey: request.IdempotencyKey,
				Operation:      adapter.Operation(request.Operation),
				Action:         request.Action,
				Actor:          principal.Identity,
				Effective:      principal.Effective,
				CorrelationID:  r.Header.Get(api.RequestIDHeader),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusAccepted, submitted)
		},
	})

	registry.Add(api.Operation{
		ID:         "runComponentOperation",
		Method:     http.MethodPost,
		Path:       executionsPath,
		Summary:    "Execute the approved component operation through its adapter and record every step's observation",
		Tags:       []string{"component"},
		Grant:      api.Grant{Verb: "write", Object: objectComponentOperation},
		Mutating:   true,
		ScopeParam: clusterParameter,
		ScopeIn:    api.ScopeInPath,
		Response:   RunReport{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			if _, ok := principalOf(w, r); !ok {
				return
			}
			report, err := service.Run(r.Context(), RunInput{
				Locator:       locatorOf(r),
				OperationID:   r.PathValue(operationIDField),
				CorrelationID: r.Header.Get(api.RequestIDHeader),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, report)
		},
	})

	registry.Add(api.Operation{
		ID:         "getComponentOperation",
		Method:     http.MethodGet,
		Path:       componentPath,
		Summary:    "Read one component operation with its approved plan, its recovery prerequisites and every step's observation",
		Tags:       []string{"component"},
		Grant:      api.Grant{Verb: "read", Object: objectComponentOperation},
		ScopeParam: clusterParameter,
		ScopeIn:    api.ScopeInPath,
		Response:   Record{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			if _, ok := principalOf(w, r); !ok {
				return
			}
			record, err := service.Get(r.Context(), GetInput{
				Locator:     locatorOf(r),
				OperationID: r.PathValue(operationIDField),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, record)
		},
	})

	registerState(registry, service)
	registerCommand(registry, service)
}

func registerCommand(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "getComponentOperationCommand",
		Method:     http.MethodGet,
		Path:       commandPath,
		Summary:    "Read the literal command of one native action operation, revealed behind its recorded digest",
		Tags:       []string{"component"},
		Grant:      api.Grant{Verb: "read", Object: objectComponentOperation},
		ScopeParam: clusterParameter,
		ScopeIn:    api.ScopeInPath,
		Response:   Command{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			if _, ok := principalOf(w, r); !ok {
				return
			}
			command, err := service.Command(r.Context(), GetInput{
				Locator:     locatorOf(r),
				OperationID: r.PathValue(operationIDField),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, command)
		},
	})
}

func registerState(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "getRoleInstanceState",
		Method:     http.MethodGet,
		Path:       statePath,
		Summary:    "Read the placed state of one Service Role Instance, with maintenance as its own state",
		Tags:       []string{"component"},
		Grant:      api.Grant{Verb: "read", Object: objectComponentOperation},
		ScopeParam: clusterParameter,
		ScopeIn:    api.ScopeInPath,
		Response:   RoleInstanceState{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			if _, ok := principalOf(w, r); !ok {
				return
			}
			record, err := service.State(r.Context(), locatorOf(r))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, record)
		},
	})
}

func locatorOf(r *http.Request) Locator {
	return Locator{
		Cluster:  r.PathValue(clusterParameter),
		HostID:   r.PathValue("host"),
		Service:  r.PathValue("service"),
		Role:     r.PathValue("role"),
		Instance: r.PathValue("instance"),
	}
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
	var field *operation.FieldError
	if errors.As(err, &field) {
		api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{
			"field":  field.Field,
			"reason": field.Reason,
		})
		return
	}
	if errors.Is(err, operation.ErrNotFound) {
		api.Fail(w, r, http.StatusNotFound, api.CodeNotFound, map[string]string{"reason": ReasonOperationNotFound})
		return
	}
	if errors.Is(err, operation.ErrIdempotencyMismatch) {
		api.Fail(w, r, http.StatusConflict, api.CodeConflict, map[string]string{"reason": "idempotency_mismatch"})
		return
	}
	slog.Error("component: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}

func unavailable(w http.ResponseWriter, r *http.Request) {
	api.Fail(w, r, http.StatusServiceUnavailable, api.CodeUnavailable, map[string]string{
		"component": api.ComponentDatabase,
		"reason":    api.ReasonDatabaseUnreachable,
	})
}
