package configuration

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

const (
	objectConfiguration = "configuration"

	previewPath    = "/api/v1/clusters/{cluster}/configuration/{definition}/{role}/preview"
	nativePath     = "/api/v1/clusters/{cluster}/configuration/{definition}/{role}/native"
	nativeEntry    = nativePath + "/{instance}/{key}"
	changesPath    = "/api/v1/clusters/{cluster}/configuration/{definition}/{role}/changes"
	changePath     = "/api/v1/clusters/{cluster}/configuration/{definition}/{role}/changes/{version}"
	statesPath     = "/api/v1/clusters/{cluster}/configuration/{definition}/{role}/states"
	distributePath = changePath + "/distribute"
	restartPath    = changePath + "/restart"
	driftPath      = "/api/v1/clusters/{cluster}/configuration/{definition}/{role}/drift"
	driftVerify    = driftPath + "/verify"
	driftRestore   = driftPath + "/{drift}/restore"

	maxBodyBytes = 1 << 20
)

type ValuesRequest struct {
	Baseline  map[string]string            `json:"baseline"`
	Overrides map[string]map[string]string `json:"overrides,omitempty"`
}

type NativeRequest struct {
	Instance string `json:"instance"`
	Key      string `json:"key"`
	Value    string `json:"value"`
}

type RestartRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
}

type RestoreDriftRequest struct {
	ApprovedObservedDigest string `json:"approved_observed_digest"`
	IdempotencyKey         string `json:"idempotency_key"`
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
		ID:         "addNativeSnippet",
		Method:     http.MethodPost,
		Path:       nativePath,
		Summary:    "Admit one native configuration key for one Service Role Instance, tagged native and validated against the typed surface",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "write", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    NativeRequest{},
		Response:   Snippet{},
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
			var request NativeRequest
			if !decodeNative(w, r, &request) {
				return
			}
			snippet, err := service.AddSnippet(r.Context(), SnippetInput{
				Cluster:    r.PathValue("cluster"),
				Definition: r.PathValue("definition"),
				Role:       r.PathValue("role"),
				Instance:   request.Instance,
				Key:        request.Key,
				Value:      request.Value,
				Actor:      principal.Identity,
				Effective:  principal.Effective,
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusCreated, snippet)
		},
	})

	registry.Add(api.Operation{
		ID:         "removeNativeSnippet",
		Method:     http.MethodDelete,
		Path:       nativeEntry,
		Summary:    "Remove one native configuration key from one Service Role Instance and record the removal as native",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "write", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Response:   Snippet{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			snippet, err := service.RemoveSnippet(r.Context(), SnippetKey{
				Cluster:    r.PathValue("cluster"),
				Definition: r.PathValue("definition"),
				Role:       r.PathValue("role"),
				Instance:   r.PathValue("instance"),
				Key:        r.PathValue("key"),
				Actor:      principal.Identity,
				Effective:  principal.Effective,
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, snippet)
		},
	})

	registry.Add(api.Operation{
		ID:         "listNativeSnippets",
		Method:     http.MethodGet,
		Path:       nativePath,
		Summary:    "Read the native snippets of one Service Role, each tagged native with the actor that entered it",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "read", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   SnippetList{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			snippets, err := service.Snippets(r.Context(), r.PathValue("cluster"), r.PathValue("definition"), r.PathValue("role"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, snippets)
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
			version, refused := versionOf(w, r)
			if refused {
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

	registry.Add(api.Operation{
		ID:         "getConfigurationStates",
		Method:     http.MethodGet,
		Path:       statesPath,
		Summary:    "Read the desired, distributed, effective and pending-restart states of every Service Role Instance of one Role Configuration Group, separately",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "read", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   States{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			states, err := service.States(r.Context(), r.PathValue("cluster"), r.PathValue("definition"), r.PathValue("role"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, states)
		},
	})

	registry.Add(api.Operation{
		ID:         "listConfigurationDrift",
		Method:     http.MethodGet,
		Path:       driftPath,
		Summary:    "Read every detected difference between the approved distributed digest and the digest the host file carries, per Service Role Instance and file",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "read", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   DriftList{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			drifts, err := service.Drifts(r.Context(), r.PathValue("cluster"), r.PathValue("definition"), r.PathValue("role"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, drifts)
		},
	})

	registry.Add(api.Operation{
		ID:         "verifyConfigurationDrift",
		Method:     http.MethodPost,
		Path:       driftVerify,
		Summary:    "Re-observe every Service Role Instance of one Role Configuration Group now, record the drift it finds against the approved digests and report the observed digests",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "write", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Response:   DriftReport{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			report, err := service.Verify(r.Context(), VerifyInput{
				Cluster:       r.PathValue("cluster"),
				Definition:    r.PathValue("definition"),
				Role:          r.PathValue("role"),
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
		ID:         "restoreConfigurationDrift",
		Method:     http.MethodPost,
		Path:       driftRestore,
		Summary:    "Restore the approved baseline digest of one drifted file as an explicit approved action with its own operation and audit record, refusing without approval and re-observing afterwards",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "write", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    RestoreDriftRequest{},
		Response:   Restore{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request RestoreDriftRequest
			if !decode(w, r, &request) {
				return
			}
			restored, err := service.Restore(r.Context(), RestoreInput{
				Cluster:                r.PathValue("cluster"),
				Definition:             r.PathValue("definition"),
				Role:                   r.PathValue("role"),
				DriftID:                r.PathValue("drift"),
				ApprovedObservedDigest: request.ApprovedObservedDigest,
				IdempotencyKey:         request.IdempotencyKey,
				Actor:                  principal.Identity,
				Effective:              principal.Effective,
				CorrelationID:          r.Header.Get(api.RequestIDHeader),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, restored)
		},
	})

	registry.Add(api.Operation{
		ID:         "distributeConfigurationChange",
		Method:     http.MethodPost,
		Path:       distributePath,
		Summary:    "Distribute one recorded change on the host by the Agent — staged under the role's staging path, installed to its declared literal destination and read back for its effective digest — and record the file digests it placed, leaving the restart pending until it is observed",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "write", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Response:   Distribution{},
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
			version, refused := versionOf(w, r)
			if refused {
				return
			}
			distribution, err := service.Distribute(r.Context(), DistributeInput{
				Cluster:       r.PathValue("cluster"),
				Definition:    r.PathValue("definition"),
				Role:          r.PathValue("role"),
				Version:       version,
				Actor:         principal.Identity,
				Effective:     principal.Effective,
				CorrelationID: r.Header.Get(api.RequestIDHeader),
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusAccepted, distribution)
		},
	})

	registry.Add(api.Operation{
		ID:         "restartConfigurationChange",
		Method:     http.MethodPost,
		Path:       restartPath,
		Summary:    "Submit the restart of one distributed change as an intent the Agent executes through the agent account, and report whether the restart has been observed",
		Tags:       []string{"configuration"},
		Grant:      api.Grant{Verb: "write", Object: objectConfiguration},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    RestartRequest{},
		Response:   Restart{},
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
			version, refused := versionOf(w, r)
			if refused {
				return
			}
			var request RestartRequest
			if !decode(w, r, &request) {
				return
			}
			restart, err := service.Restart(r.Context(), RestartInput{
				DistributeInput: DistributeInput{
					Cluster:       r.PathValue("cluster"),
					Definition:    r.PathValue("definition"),
					Role:          r.PathValue("role"),
					Version:       version,
					Actor:         principal.Identity,
					Effective:     principal.Effective,
					CorrelationID: r.Header.Get(api.RequestIDHeader),
				},
				IdempotencyKey: request.IdempotencyKey,
			})
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusAccepted, restart)
		},
	})
}

func versionOf(w http.ResponseWriter, r *http.Request) (int, bool) {
	version, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || version < 1 {
		api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": "version", "reason": "malformed"})
		return 0, true
	}
	return version, false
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

func decodeNative(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if field := unknownField(err); wholeFileField(field) {
			api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": field, "reason": ReasonWholeFileNotAdmitted})
			return false
		}
		api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": "body"})
		return false
	}
	return true
}

func unknownField(err error) string {
	const marker = `unknown field "`
	message := err.Error()
	index := strings.Index(message, marker)
	if index < 0 {
		return ""
	}
	return strings.TrimSuffix(message[index+len(marker):], `"`)
}

func wholeFileField(field string) bool {
	switch field {
	case "file", "contents", "content", "path", "import", "template":
		return true
	}
	return false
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
	case ReasonUnknownRole, ReasonUnknownDefinition, ReasonChangeNotFound, ReasonSnippetNotFound, ReasonDriftNotFound:
		code = api.CodeNotFound
	case ReasonVersionConflict:
		code = api.CodeConflict
	case ReasonApprovalRequired, ReasonApprovalStale, ReasonDriftPending, ReasonDriftNotOpen:
		code = api.CodePreconditionFailed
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
