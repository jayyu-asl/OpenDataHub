package delivery

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
)

const (
	maxBodyBytes = 1 << 20

	objectOfflineInstall   = "offline_install"
	objectBundleActivation = "bundle_activation"

	installPath    = "/api/v1/clusters/{cluster}/hosts/{host}/delivery/install"
	executionPath  = "/api/v1/clusters/{cluster}/hosts/{host}/delivery/install/execution"
	bundlesPath    = "/api/v1/clusters/{cluster}/hosts/{host}/bundles"
	transitionPath = "/api/v1/clusters/{cluster}/hosts/{host}/bundles/{bundle}/transitions"
	recoveryPath   = "/api/v1/clusters/{cluster}/hosts/{host}/bundles/{bundle}/recovery"
)

type CreateInstallRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
}

type RunInstallRequest struct {
	OperationID string `json:"operation_id"`
}

type TransitionRequest struct {
	State         State  `json:"state"`
	MediaRevision string `json:"media_revision,omitempty"`
	Claim         string `json:"claim,omitempty"`
}

type RecoveryRequest struct {
	Required bool `json:"required"`
}

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "createHostOfflineInstall",
		Success:    http.StatusCreated,
		Method:     http.MethodPost,
		Path:       installPath,
		Summary:    "Submit the approved operation that installs the declared packages of one inventory host from the signed offline repository",
		Tags:       []string{"delivery"},
		Grant:      api.Grant{Verb: "write", Object: objectOfflineInstall},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    CreateInstallRequest{},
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
			var request CreateInstallRequest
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
		ID:         "runHostOfflineInstall",
		Method:     http.MethodPost,
		Path:       executionPath,
		Summary:    "Execute the approved offline install operation of one inventory host over the verified SSH route",
		Tags:       []string{"delivery"},
		Grant:      api.Grant{Verb: "write", Object: objectOfflineInstall},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    RunInstallRequest{},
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
			var request RunInstallRequest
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

	registry.Add(api.Operation{
		ID:         "transitionHostBundle",
		Method:     http.MethodPost,
		Path:       transitionPath,
		Summary:    "Record one activation state of one bundle on one inventory host",
		Tags:       []string{"delivery"},
		Grant:      api.Grant{Verb: "write", Object: objectBundleActivation},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    TransitionRequest{},
		Response:   BundleState{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request TransitionRequest
			if !decode(w, r, &request) {
				return
			}
			state, err := service.Transition(r.Context(), TransitionInput{
				Cluster:       r.PathValue("cluster"),
				HostID:        r.PathValue("host"),
				BundleID:      r.PathValue("bundle"),
				State:         request.State,
				MediaRevision: request.MediaRevision,
				Claim:         request.Claim,
				Principal:     principal,
				CorrelationID: r.Header.Get(api.RequestIDHeader),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, state)
		},
	})

	registry.Add(api.Operation{
		ID:         "setHostBundleRecovery",
		Method:     http.MethodPost,
		Path:       recoveryPath,
		Summary:    "Declare whether one bundle on one inventory host must be retained for recovery",
		Tags:       []string{"delivery"},
		Grant:      api.Grant{Verb: "write", Object: objectBundleActivation},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    RecoveryRequest{},
		Response:   BundleState{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request RecoveryRequest
			if !decode(w, r, &request) {
				return
			}
			state, err := service.SetRecovery(r.Context(), RecoveryInput{
				Cluster:       r.PathValue("cluster"),
				HostID:        r.PathValue("host"),
				BundleID:      r.PathValue("bundle"),
				Required:      request.Required,
				Principal:     principal,
				CorrelationID: r.Header.Get(api.RequestIDHeader),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, state)
		},
	})

	registry.Add(api.Operation{
		ID:         "listHostBundles",
		Method:     http.MethodGet,
		Path:       bundlesPath,
		Summary:    "Read the activation states of every bundle recorded on one inventory host and the payload boundary they are held under",
		Tags:       []string{"delivery"},
		Grant:      api.Grant{Verb: "read", Object: objectBundleActivation},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   Report{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			report, err := service.Report(r.Context(), r.PathValue("cluster"), r.PathValue("host"))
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
		if errors.Is(err, ErrUnknownState) {
			api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": "state", "reason": ReasonUnknownState})
			return false
		}
		api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": "body"})
		return false
	}
	return true
}

func refuse(w http.ResponseWriter, r *http.Request, err error) {
	if api.FailDenial(w, r, err) {
		return
	}
	slog.Error("delivery: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}
