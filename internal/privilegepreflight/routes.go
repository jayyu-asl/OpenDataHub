package privilegepreflight

import (
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

const (
	hostPreflightPath = "/api/v1/clusters/{cluster}/hosts/{host}/privilege-preflight"

	objectPrivilegePreflight = "privilege_preflight"
)

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "getClusterHostPrivilegePreflight",
		Method:     http.MethodGet,
		Path:       hostPreflightPath,
		Summary:    "Read the effective privileges recorded for one inventory host and the entries its intended roles are missing",
		Tags:       []string{"privilege"},
		Grant:      api.Grant{Verb: "read", Object: objectPrivilegePreflight},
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

func refuse(w http.ResponseWriter, r *http.Request, err error) {
	if api.FailDenial(w, r, err) {
		return
	}
	slog.Error("privilegepreflight: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}
