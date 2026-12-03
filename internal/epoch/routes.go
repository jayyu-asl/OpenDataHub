package epoch

import (
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:       "getEpoch",
		Method:   http.MethodGet,
		Path:     "/api/v1/epoch",
		Summary:  "Report the current Controller Epoch and this Manager's role",
		Tags:     []string{"epoch"},
		Response: Status{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				api.Fail(w, r, http.StatusServiceUnavailable, api.CodeUnavailable, map[string]string{
					"component": api.ComponentDatabase,
					"reason":    api.ReasonDatabaseUnreachable,
				})
				return
			}
			status, err := service.Snapshot(r.Context())
			if err != nil {
				slog.Error("epoch: cannot report the controller epoch", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
				api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, status)
		},
	})
}
