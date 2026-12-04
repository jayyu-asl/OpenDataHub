package roleprep

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
)

const (
	maxBodyBytes          = 1 << 20
	objectRolePreparation = "host_role_preparation"
	objectRoleDataPath    = "role_data_path"
)

type CreateRolePreparationRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
}

type RunRolePreparationRequest struct {
	OperationID string `json:"operation_id"`
}

type DataPathList struct {
	Paths []DataPath `json:"paths"`
}

type RolePreparationSubmission struct {
	Operations []operation.Operation `json:"operations"`
}

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "createHostRolePreparation",
		Success:    http.StatusCreated,
		Method:     http.MethodPost,
		Path:       "/api/v1/clusters/{cluster}/hosts/{host}/role-preparation",
		Summary:    "Submit the approved operation that prepares the role accounts, homes and declared role paths of one inventory host",
		Tags:       []string{"role-preparation"},
		Grant:      api.Grant{Verb: "write", Object: objectRolePreparation},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    CreateRolePreparationRequest{},
		Response:   RolePreparationSubmission{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request CreateRolePreparationRequest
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
			api.WriteJSON(w, r, http.StatusCreated, RolePreparationSubmission{Operations: submitted})
		},
	})

	registry.Add(api.Operation{
		ID:         "runHostRolePreparation",
		Method:     http.MethodPost,
		Path:       "/api/v1/clusters/{cluster}/hosts/{host}/role-preparation/execution",
		Summary:    "Execute the approved role preparation operation of one inventory host over the verified SSH route",
		Tags:       []string{"role-preparation"},
		Grant:      api.Grant{Verb: "write", Object: objectRolePreparation},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    RunRolePreparationRequest{},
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
			var request RunRolePreparationRequest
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
		ID:         "listHostRoleDataPathProposals",
		Method:     http.MethodGet,
		Path:       "/api/v1/clusters/{cluster}/hosts/{host}/role-data-paths/proposals",
		Summary:    "Read the role data path candidates the mounts of one inventory host actually offer",
		Tags:       []string{"role-preparation"},
		Grant:      api.Grant{Verb: "read", Object: objectRoleDataPath},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   ProposalReport{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			report, err := service.Proposals(r.Context(), r.PathValue("cluster"), r.PathValue("host"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, report)
		},
	})

	registry.Add(api.Operation{
		ID:         "listHostRoleDataPaths",
		Method:     http.MethodGet,
		Path:       "/api/v1/clusters/{cluster}/hosts/{host}/role-data-paths",
		Summary:    "Read the confirmed role data paths of one inventory host",
		Tags:       []string{"role-preparation"},
		Grant:      api.Grant{Verb: "read", Object: objectRoleDataPath},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   DataPathList{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			confirmed, err := service.Confirmed(r.Context(), r.PathValue("cluster"), r.PathValue("host"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, DataPathList{Paths: confirmed})
		},
	})

	registry.Add(api.Operation{
		ID:         "confirmHostRoleDataPath",
		Method:     http.MethodPut,
		Path:       "/api/v1/clusters/{cluster}/hosts/{host}/role-data-paths",
		Summary:    "Confirm the role data path of one role instance on one inventory host",
		Tags:       []string{"role-preparation"},
		Grant:      api.Grant{Verb: "write", Object: objectRoleDataPath},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    ConfirmRequest{},
		Response:   DataPath{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request ConfirmRequest
			if !decode(w, r, &request) {
				return
			}
			confirmed, err := service.Confirm(r.Context(), principal, r.PathValue("cluster"), r.PathValue("host"), request)
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, confirmed)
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
	slog.Error("roleprep: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}
