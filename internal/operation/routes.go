package operation

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

const (
	clusterOperationsPath = "/api/v1/clusters/{cluster}/operations"
	clusterOperationPath  = "/api/v1/clusters/{cluster}/operations/{operation_id}"
	managerOperationsPath = "/api/v1/operations"
	managerOperationPath  = "/api/v1/operations/{operation_id}"

	clusterOperationCancelPath = "/api/v1/clusters/{cluster}/operations/{operation_id}/cancel"
	managerOperationCancelPath = "/api/v1/operations/{operation_id}/cancel"
	clusterIntentDecisionPath  = "/api/v1/clusters/{cluster}/operations/{operation_id}/intents/{intent_id}/decision"

	operationIDParameter = "operation_id"
	intentIDParameter    = "intent_id"

	serviceQuery  = "service"
	hostQuery     = "host"
	stateQuery    = "state"
	limitQuery    = "limit"
	decisionField = "decision"

	ReasonIdempotencyMismatch = "idempotency_mismatch"
	ReasonTerminal            = "terminal"
	ReasonNotOpen             = "not_open"

	maxBodyBytes = 1 << 20
)

type DecisionRequest struct {
	Decision string `json:"decision"`
}

type SubmitRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
	Kind           string `json:"kind"`
	Plan           Plan   `json:"plan"`
}

type SubmitResponse struct {
	OperationID        string `json:"operation_id"`
	State              string `json:"state"`
	Replayed           bool   `json:"replayed"`
	CrossClusterImpact bool   `json:"cross_cluster_impact"`
}

type HistoryResponse struct {
	Operations []Summary `json:"operations"`
}

var historyQuery = []api.QueryParam{
	{Name: serviceQuery},
	{Name: hostQuery},
	{Name: stateQuery},
	{Name: limitQuery},
}

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "submitClusterOperation",
		Method:     http.MethodPost,
		Path:       clusterOperationsPath,
		Summary:    "Submit one approved operation in a Managed Cluster",
		Tags:       []string{"operation"},
		Grant:      api.Grant{Verb: "write", Object: "operation"},
		Mutating:   true,
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Request:    SubmitRequest{},
		Response:   SubmitResponse{},
		Success:    http.StatusCreated,
		Handler:    submitHandler(service),
	})

	registry.Add(api.Operation{
		ID:         "getClusterOperation",
		Method:     http.MethodGet,
		Path:       clusterOperationPath,
		Summary:    "Read one operation of a Managed Cluster with its approved plan and derived progress",
		Tags:       []string{"operation"},
		Grant:      api.Grant{Verb: "read", Object: "operation"},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   Operation{},
		Handler:    getHandler(service),
	})

	registry.Add(api.Operation{
		ID:         "listClusterOperations",
		Method:     http.MethodGet,
		Path:       clusterOperationsPath,
		Summary:    "List the operation history of a Managed Cluster by service and host",
		Tags:       []string{"operation"},
		Grant:      api.Grant{Verb: "read", Object: "operation"},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Query:      historyQuery,
		Response:   HistoryResponse{},
		Handler:    historyHandler(service),
	})

	registry.Add(api.Operation{
		ID:          "submitManagerOperation",
		Method:      http.MethodPost,
		Path:        managerOperationsPath,
		Summary:     "Submit one approved operation across Managed Clusters, stating the cross-cluster impact",
		Tags:        []string{"operation"},
		Grant:       api.Grant{Scope: "*", Verb: "write", Object: "operation"},
		ManagerWide: true,
		Mutating:    true,
		Request:     SubmitRequest{},
		Response:    SubmitResponse{},
		Success:     http.StatusCreated,
		Handler:     submitHandler(service),
	})

	registry.Add(api.Operation{
		ID:          "getManagerOperation",
		Method:      http.MethodGet,
		Path:        managerOperationPath,
		Summary:     "Read one operation submitted across Managed Clusters",
		Tags:        []string{"operation"},
		Grant:       api.Grant{Scope: "*", Verb: "read", Object: "operation"},
		ManagerWide: true,
		Response:    Operation{},
		Handler:     getHandler(service),
	})

	registry.Add(api.Operation{
		ID:         "cancelClusterOperation",
		Method:     http.MethodPost,
		Path:       clusterOperationCancelPath,
		Summary:    "Cancel one operation of a Managed Cluster; intents that never ran are cancelled and running ones wait for an observed stop",
		Tags:       []string{"operation"},
		Grant:      api.Grant{Verb: "write", Object: "operation"},
		Mutating:   true,
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   Operation{},
		Handler:    cancelHandler(service),
	})

	registry.Add(api.Operation{
		ID:          "cancelManagerOperation",
		Method:      http.MethodPost,
		Path:        managerOperationCancelPath,
		Summary:     "Cancel one operation submitted across Managed Clusters, stating the cross-cluster impact",
		Tags:        []string{"operation"},
		Grant:       api.Grant{Scope: "*", Verb: "write", Object: "operation"},
		ManagerWide: true,
		Mutating:    true,
		Response:    Operation{},
		Handler:     cancelHandler(service),
	})

	registry.Add(api.Operation{
		ID:         "decideClusterOperationIntent",
		Method:     http.MethodPost,
		Path:       clusterIntentDecisionPath,
		Summary:    "Decide one unresolved or cancelling target intent of a Managed Cluster operation",
		Tags:       []string{"operation"},
		Grant:      api.Grant{Verb: "write", Object: "operation"},
		Mutating:   true,
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Request:    DecisionRequest{},
		Response:   Operation{},
		Handler:    decisionHandler(service),
	})
}

func submitHandler(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			unavailable(w, r)
			return
		}
		principal, ok := api.PrincipalFrom(r.Context())
		if !ok {
			api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
			return
		}

		var request SubmitRequest
		if !decode(w, r, &request) {
			return
		}

		result, err := service.Submit(r.Context(), Submission{
			Scope:          principal.Scope,
			IdempotencyKey: request.IdempotencyKey,
			Kind:           Kind(request.Kind),
			Plan:           request.Plan,
			Actor:          principal.Identity,
			Effective:      principal.Effective,
			CorrelationID:  r.Header.Get(api.RequestIDHeader),
		})
		if err != nil {
			refuse(w, r, err)
			return
		}

		api.WriteJSON(w, r, http.StatusCreated, SubmitResponse{
			OperationID:        result.Operation.ID,
			State:              result.Operation.State,
			Replayed:           result.Replayed,
			CrossClusterImpact: principal.Scope == api.ManagerScope,
		})
	}
}

func getHandler(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			unavailable(w, r)
			return
		}
		principal, ok := api.PrincipalFrom(r.Context())
		if !ok {
			api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
			return
		}

		record, err := service.Get(r.Context(), principal.Scope, r.PathValue(operationIDParameter))
		if err != nil {
			refuse(w, r, err)
			return
		}
		api.WriteJSON(w, r, http.StatusOK, record)
	}
}

func historyHandler(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			unavailable(w, r)
			return
		}
		principal, ok := api.PrincipalFrom(r.Context())
		if !ok {
			api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
			return
		}

		query := r.URL.Query()
		filter := HistoryFilter{
			Scope:   principal.Scope,
			Service: query.Get(serviceQuery),
			Host:    query.Get(hostQuery),
			State:   query.Get(stateQuery),
		}
		if raw := query.Get(limitQuery); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > maxHistoryLimit {
				api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{
					"field":  limitQuery,
					"reason": ReasonMalformed,
				})
				return
			}
			filter.Limit = parsed
		}

		summaries, err := service.History(r.Context(), filter)
		if err != nil {
			refuse(w, r, err)
			return
		}
		api.WriteJSON(w, r, http.StatusOK, HistoryResponse{Operations: summaries})
	}
}

func cancelHandler(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			unavailable(w, r)
			return
		}
		principal, ok := api.PrincipalFrom(r.Context())
		if !ok {
			api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
			return
		}

		record, err := service.Cancel(r.Context(), CancelInput{
			Scope:         principal.Scope,
			OperationID:   r.PathValue(operationIDParameter),
			Actor:         principal.Identity,
			Effective:     principal.Effective,
			CorrelationID: r.Header.Get(api.RequestIDHeader),
		})
		if err != nil {
			refuse(w, r, err)
			return
		}
		api.WriteJSON(w, r, http.StatusOK, record)
	}
}

func decisionHandler(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			unavailable(w, r)
			return
		}
		principal, ok := api.PrincipalFrom(r.Context())
		if !ok {
			api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
			return
		}

		var request DecisionRequest
		if !decode(w, r, &request) {
			return
		}
		if request.Decision == "" {
			api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{
				"field":  decisionField,
				"reason": ReasonRequired,
			})
			return
		}

		record, err := service.Decide(r.Context(), DecisionInput{
			Scope:         principal.Scope,
			OperationID:   r.PathValue(operationIDParameter),
			IntentID:      r.PathValue(intentIDParameter),
			Decision:      request.Decision,
			Actor:         principal.Identity,
			Effective:     principal.Effective,
			CorrelationID: r.Header.Get(api.RequestIDHeader),
		})
		if err != nil {
			refuse(w, r, err)
			return
		}
		api.WriteJSON(w, r, http.StatusOK, record)
	}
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
	var field *FieldError
	if errors.As(err, &field) {
		api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{
			"field":  field.Field,
			"reason": field.Reason,
		})
		return
	}
	if errors.Is(err, ErrIdempotencyMismatch) {
		api.Fail(w, r, http.StatusConflict, api.CodeConflict, map[string]string{"reason": ReasonIdempotencyMismatch})
		return
	}
	if errors.Is(err, ErrOperationTerminal) {
		api.Fail(w, r, http.StatusConflict, api.CodeConflict, map[string]string{"reason": ReasonTerminal})
		return
	}
	if errors.Is(err, ErrIntentNotOpen) {
		api.Fail(w, r, http.StatusConflict, api.CodeConflict, map[string]string{"reason": ReasonNotOpen})
		return
	}
	if errors.Is(err, ErrDecisionUnknown) {
		api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{
			"field":  decisionField,
			"reason": ReasonUnknown,
		})
		return
	}
	if errors.Is(err, ErrNotFound) {
		api.Fail(w, r, http.StatusNotFound, api.CodeNotFound, nil)
		return
	}
	slog.Error("operation: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}

func unavailable(w http.ResponseWriter, r *http.Request) {
	api.Fail(w, r, http.StatusServiceUnavailable, api.CodeUnavailable, map[string]string{
		"component": api.ComponentDatabase,
		"reason":    api.ReasonDatabaseUnreachable,
	})
}
