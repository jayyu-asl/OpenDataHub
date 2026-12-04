package coverage

import (
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

const clusterCoveragePath = "/api/v1/clusters/{cluster}/privilege-coverage"

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "getClusterPrivilegeCoverage",
		Method:     http.MethodGet,
		Path:       clusterCoveragePath,
		Summary:    "Read the privilege coverage of every role instance a Managed Cluster intends to place",
		Tags:       []string{"privilege"},
		Grant:      api.Grant{Verb: "read", Object: objectPrivilegeCoverage},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   Report{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			report, err := service.Report(r.Context(), r.PathValue("cluster"))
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
	slog.Error("coverage: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}
