package handoff

import (
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

const (
	clusterPacketPath = "/api/v1/clusters/{cluster}/handoff-packet"
	objectPacket      = "handoff_packet"
)

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:         "getClusterHandoffPacket",
		Method:     http.MethodGet,
		Path:       clusterPacketPath,
		Summary:    "Read the handoff packet generated from the role manifest and the recorded deployment of one Managed Cluster",
		Tags:       []string{"handoff"},
		Grant:      api.Grant{Verb: "read", Object: objectPacket},
		ScopeParam: "cluster",
		ScopeIn:    api.ScopeInPath,
		Response:   Packet{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			packet, err := service.Packet(r.Context(), r.PathValue("cluster"))
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, packet)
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
	slog.Error("handoff: cannot serve the request", "request_id", r.Header.Get(api.RequestIDHeader), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}
