package inventory

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

const maxBodyBytes = 1 << 20

type CreateClusterRequest struct {
	Name string `json:"name"`
}

type CreateHostRequest struct {
	DNSName               string         `json:"dns_name"`
	SSHHostKeyFingerprint string         `json:"ssh_host_key_fingerprint"`
	IntendedRoles         []IntendedRole `json:"intended_roles"`
}

type ClusterListResponse struct {
	Clusters []Cluster `json:"clusters"`
}

type HostListResponse struct {
	Hosts []Host `json:"hosts"`
}

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:          "createCluster",
		Success:     http.StatusCreated,
		Method:      http.MethodPost,
		Path:        "/api/v1/clusters",
		Summary:     "Create a Managed Cluster",
		Tags:        []string{"inventory"},
		Grant:       api.Grant{Verb: "write", Object: objectCluster},
		ManagerWide: true,
		Mutating:    true,
		Request:     CreateClusterRequest{},
		Response:    Cluster{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request CreateClusterRequest
			if !decode(w, r, &request) {
				return
			}
			created, err := service.CreateCluster(r.Context(), principal, request.Name)
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusCreated, created)
		},
	})

	registry.Add(api.Operation{
		ID:       "listClusters",
		Method:   http.MethodGet,
		Path:     "/api/v1/clusters",
		Summary:  "List the Managed Clusters visible to the signed-in identity",
		Tags:     []string{"inventory"},
		Response: ClusterListResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			clusters, err := service.ListClusters(r.Context(), principal)
			if err != nil {
				refuse(w, r, err)
				return
			}
			if clusters == nil {
				clusters = []Cluster{}
			}
			api.WriteJSON(w, r, http.StatusOK, ClusterListResponse{Clusters: clusters})
		},
	})

	registry.Add(api.Operation{
		ID:         "createHost",
		Success:    http.StatusCreated,
		Method:     http.MethodPost,
		Path:       "/api/v1/clusters/{cluster}/hosts",
		Summary:    "Add a host to a Managed Cluster inventory",
		Tags:       []string{"inventory"},
		Grant:      api.Grant{Verb: "write", Object: objectHost},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Request:    CreateHostRequest{},
		Response:   Host{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			var request CreateHostRequest
			if !decode(w, r, &request) {
				return
			}
			created, err := service.CreateHost(r.Context(), principal, r.PathValue("cluster"), request.DNSName, request.SSHHostKeyFingerprint, request.IntendedRoles)
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusCreated, created)
		},
	})

	registry.Add(api.Operation{
		ID:         "listHosts",
		Method:     http.MethodGet,
		Path:       "/api/v1/clusters/{cluster}/hosts",
		Summary:    "List the hosts of a Managed Cluster inventory",
		Tags:       []string{"inventory"},
		Grant:      api.Grant{Verb: "read", Object: objectHost},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   HostListResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			hosts, err := service.ListHosts(r.Context(), r.PathValue("cluster"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			if hosts == nil {
				hosts = []Host{}
			}
			api.WriteJSON(w, r, http.StatusOK, HostListResponse{Hosts: hosts})
		},
	})

	registry.Add(api.Operation{
		ID:         "revokeHost",
		Method:     http.MethodPost,
		Path:       "/api/v1/clusters/{cluster}/hosts/{host}/revocation",
		Summary:    "Remove a host from the authorization set",
		Tags:       []string{"inventory"},
		Grant:      api.Grant{Verb: "write", Object: objectHost},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Response:   Revocation{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			revocation, err := service.RevokeHost(r.Context(), principal, r.PathValue("cluster"), r.PathValue("host"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, revocation)
		},
	})

	registry.Add(api.Operation{
		ID:         "createEnrollmentToken",
		Success:    http.StatusCreated,
		Method:     http.MethodPost,
		Path:       "/api/v1/clusters/{cluster}/hosts/{host}/enrollment-tokens",
		Summary:    "Issue a single-use enrollment token for an inventory host",
		Tags:       []string{"inventory"},
		Grant:      api.Grant{Verb: "write", Object: objectEnrollmentToken},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Mutating:   true,
		Response:   IssuedToken{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := principalOf(w, r)
			if !ok {
				return
			}
			issued, err := service.IssueEnrollmentToken(r.Context(), principal, r.PathValue("cluster"), r.PathValue("host"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusCreated, issued)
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
	slog.Error("inventory: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}
