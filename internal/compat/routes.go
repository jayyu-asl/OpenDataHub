package compat

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

const (
	transitionsPath         = "/api/v1/upgrade/transitions"
	currentTransitionPath   = "/api/v1/upgrade/transitions/current"
	agentVersionField       = "agent_version"
	maxBodyBytes            = 1 << 20
	objectUpgradeTransition = "upgrade"
)

type StartRequest struct {
	AgentVersion string `json:"agent_version"`
}

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:          "startUpgradeTransition",
		Method:      http.MethodPost,
		Path:        transitionsPath,
		Summary:     "Open one bounded old-Agent/new-Manager pairing window and state the cross-cluster impact",
		Tags:        []string{"upgrade"},
		Grant:       api.Grant{Scope: api.ManagerScope, Verb: "write", Object: objectUpgradeTransition},
		ManagerWide: true,
		Mutating:    true,
		Request:     StartRequest{},
		Response:    Transition{},
		Success:     http.StatusCreated,
		Handler:     startHandler(service),
	})

	registry.Add(api.Operation{
		ID:          "getUpgradeTransition",
		Method:      http.MethodGet,
		Path:        currentTransitionPath,
		Summary:     "Read the current upgrade pairing window and its unresolved work",
		Tags:        []string{"upgrade"},
		Grant:       api.Grant{Scope: api.ManagerScope, Verb: "read", Object: objectUpgradeTransition},
		ManagerWide: true,
		Response:    Transition{},
		Handler:     currentHandler(service),
	})
}

func startHandler(service *Service) http.HandlerFunc {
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

		var request StartRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err := decoder.Decode(&request); err != nil {
			api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": "body"})
			return
		}

		transition, err := service.Start(r.Context(), principal.Identity, request.AgentVersion)
		if err != nil {
			refuse(w, r, err)
			return
		}
		api.WriteJSON(w, r, http.StatusCreated, transition)
	}
}

func currentHandler(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			unavailable(w, r)
			return
		}

		transition, err := service.Status(r.Context())
		if err != nil {
			refuse(w, r, err)
			return
		}
		api.WriteJSON(w, r, http.StatusOK, transition)
	}
}

func refuse(w http.ResponseWriter, r *http.Request, err error) {
	if api.FailDenial(w, r, err) {
		return
	}
	if errors.Is(err, ErrTransitionOpen) {
		api.Fail(w, r, http.StatusConflict, api.CodeConflict, map[string]string{"reason": ReasonTransitionOpen})
		return
	}
	if errors.Is(err, ErrPairSupported) {
		api.Fail(w, r, http.StatusConflict, api.CodeConflict, map[string]string{"reason": ReasonPairSupported})
		return
	}
	if errors.Is(err, ErrNotFound) {
		api.Fail(w, r, http.StatusNotFound, api.CodeNotFound, map[string]string{"reason": ReasonTransitionAbsent})
		return
	}
	slog.Error("compat: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}

func unavailable(w http.ResponseWriter, r *http.Request) {
	api.Fail(w, r, http.StatusServiceUnavailable, api.CodeUnavailable, map[string]string{
		"component": api.ComponentDatabase,
		"reason":    api.ReasonDatabaseUnreachable,
	})
}
