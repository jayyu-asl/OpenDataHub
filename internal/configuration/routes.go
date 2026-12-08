package configuration

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

const (
	objectConfiguration = "configuration"

	previewPath = "/api/v1/clusters/{cluster}/configuration/{definition}/{role}/preview"
	changesPath = "/api/v1/clusters/{cluster}/configuration/{definition}/{role}/changes"
	changePath  = "/api/v1/clusters/{cluster}/configuration/{definition}/{role}/changes/{version}"

	maxBodyBytes = 1 << 20
)

type ValuesRequest struct {
	Baseline  map[string]string            `json:"baseline"`
	Overrides map[string]map[string]string `json:"overrides,omitempty"`
}

type SubmitRequest struct {
	IdempotencyKey string                       `json:"idempotency_key"`
	Baseline       map[string]string            `json:"baseline"`
	Overrides      map[string]map[string]string `json:"overrides,omitempty"`
}

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "previewConfigurationChange",
		Method:     http.MethodPost,
		Path:       previewPath,
		Summary:    "Render and validate a proposed Role Configuration Group change and show its versioned diff without recording anything",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "read", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Request:    ValuesRequest{},
		Response:   Preview{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			var request ValuesRequest
			if !decode(w, r, &request) {
				return
			}
			preview, err := service.Preview(r.Context(), PreviewInput{
				Cluster:    r.PathValue("cluster"),
				Definition: r.PathValue("definition"),
				Role:       r.PathValue("role"),
				Baseline:   request.Baseline,
				Overrides:  request.Overrides,
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, preview)
		},
	})

	registry.Add(api.Operation{
		ID:         "submitConfigurationChange",
		Method:     http.MethodPost,
		Path:       changesPath,
		Summary:    "Submit the validated change of one Role Configuration Group as a new version attributed to the actor and the approved operation",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "write", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    SubmitRequest{},
		Response:   Change{},
		Success:    http.StatusCreated,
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
			change, err := service.Submit(r.Context(), ChangeInput{
				PreviewInput: PreviewInput{
					Cluster:    r.PathValue("cluster"),
					Definition: r.PathValue("definition"),
					Role:       r.PathValue("role"),
					Baseline:   request.Baseline,
					Overrides:  request.Overrides,
				},
				IdempotencyKey: request.IdempotencyKey,
				Actor:          principal.Identity,
				Effective:      principal.Effective,
				CorrelationID:  r.Header.Get(api.RequestIDHeader),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusCreated, change)
		},
	})

	registry.Add(api.Operation{
		ID:         "listConfigurationChanges",
		Method:     http.MethodGet,
		Path:       changesPath,
		Summary:    "Read the recorded versions of one Role Configuration Group with their diffs and rendered digests",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "read", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   ChangeList{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			changes, err := service.Changes(r.Context(), r.PathValue("cluster"), r.PathValue("definition"), r.PathValue("role"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, changes)
		},
	})

	registry.Add(api.Operation{
		ID:         "getConfigurationChange",
		Method:     http.MethodGet,
		Path:       changePath,
		Summary:    "Read one recorded version of a Role Configuration Group with its diff, its actor and its operation",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "read", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   Change{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			version, err := strconv.Atoi(r.PathValue("version"))
			if err != nil || version < 1 {
				api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": "version", "reason": "malformed"})
				return
			}
			change, err := service.Change(r.Context(), r.PathValue("cluster"), r.PathValue("definition"), r.PathValue("role"), version)
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, change)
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
	var refused *Refusal
	if errors.As(err, &refused) {
		code, params := denialOf(refused)
		api.Fail(w, r, api.DenialStatus(code), code, params)
		return
	}
	if api.FailDenial(w, r, err) {
		return
	}
	slog.Error("configuration: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}

func denialOf(refused *Refusal) (string, map[string]string) {
	code := api.CodeInvalidRequest
	switch refused.Reason {
	case ReasonUnknownRole, ReasonUnknownDefinition, ReasonChangeNotFound:
		code = api.CodeNotFound
	case ReasonVersionConflict:
		code = api.CodeConflict
	case ReasonOperationUnavailable:
		code = api.CodeUnavailable
	}

	params := map[string]string{"reason": refused.Reason}
	if refused.Role != "" {
		params["role"] = refused.Role
	}
	if refused.Instance != "" {
		params["instance"] = refused.Instance
	}
	if refused.Key != "" {
		params["field"] = refused.Key
	}
	if refused.Layer != "" {
		params["layer"] = refused.Layer
	}
	for name, value := range refused.Params {
		params[name] = value
	}
	return code, params
}
