package agentchannel

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

type agentRecord struct {
	hostID       string
	cluster      string
	hostname     string
	agentID      string
	hostedBy     sql.NullString
	state        string
	certRevoked  sql.NullTime
	hostRevoked  sql.NullTime
	lastSeen     sql.NullTime
	agentVersion sql.NullString
	notAfter     time.Time
}

func (r agentRecord) revoked() bool {
	return r.certRevoked.Valid || r.hostRevoked.Valid || r.state == stateRevoked
}

type handshake struct {
	action     string
	agentID    string
	version    string
	epochSeen  int64
	checkEpoch bool
}

type pairing struct {
	compatibility bool
	verdict       compat.Verdict
	reason        string
}

func (s *Server) Hello(ctx context.Context, request *agentv1.HelloRequest) (*agentv1.HelloResponse, error) {
	handshake := handshake{
		action:     actionHello,
		agentID:    request.GetAgentId(),
		version:    request.GetAgentVersion(),
		epochSeen:  request.GetEpochSeen(),
		checkEpoch: true,
	}
	record, pairing, err := s.validateAgent(ctx, handshake)
	if err != nil {
		return nil, err
	}
	if pairing.reason != "" {
		return &agentv1.HelloResponse{Accepted: false, Epoch: s.epochValue(), Reason: pairing.reason}, nil
	}
	s.recordCompatibilityUse(ctx, record, handshake, pairing)

	if err := s.touchHost(ctx, record.hostID, handshake.agentID, handshake.version); err != nil {
		return nil, err
	}
	return &agentv1.HelloResponse{
		Accepted:          true,
		Epoch:             s.epochValue(),
		ControllerVersion: s.version,
		Compatibility:     pairing.compatibility,
	}, nil
}

func (s *Server) Heartbeat(ctx context.Context, request *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	handshake := handshake{
		action:     actionHeartbeat,
		agentID:    request.GetAgentId(),
		version:    request.GetAgentVersion(),
		epochSeen:  request.GetEpochSeen(),
		checkEpoch: true,
	}
	record, pairing, err := s.validateAgent(ctx, handshake)
	if err != nil {
		return nil, err
	}
	if pairing.reason != "" {
		return &agentv1.HeartbeatResponse{Accepted: false, Epoch: s.epochValue(), Reason: pairing.reason}, nil
	}

	if err := s.touchHost(ctx, record.hostID, handshake.agentID, ""); err != nil {
		return nil, err
	}
	return &agentv1.HeartbeatResponse{Accepted: true, Epoch: s.epochValue(), Compatibility: pairing.compatibility}, nil
}

func (s *Server) validateAgent(ctx context.Context, handshake handshake) (agentRecord, pairing, error) {
	record, found := agentRecordFrom(ctx)
	if !found {
		s.recordRefusal(ctx, handshake, record, ReasonCertificateUnknown)
		return record, pairing{reason: ReasonCertificateUnknown}, nil
	}
	if record.agentID != handshake.agentID || !record.hostedBy.Valid || record.hostedBy.String != record.agentID || record.state != stateEnrolled {
		s.recordRefusal(ctx, handshake, record, ReasonAgentMismatch)
		return record, pairing{reason: ReasonAgentMismatch}, nil
	}

	admitted, verdict, reason, err := s.pairingFor(ctx, record, handshake)
	if err != nil {
		return record, pairing{}, err
	}
	if reason != "" {
		s.recordRefusal(ctx, handshake, record, reason)
		return record, pairing{reason: reason}, nil
	}

	if handshake.checkEpoch {
		if reason := s.epochRefusal(handshake.epochSeen, record.lastSeen.Valid); reason != "" {
			s.recordRefusal(ctx, handshake, record, reason)
			return record, pairing{reason: reason}, nil
		}
	}
	return record, pairing{compatibility: admitted, verdict: verdict}, nil
}

func (s *Server) pairingFor(ctx context.Context, record agentRecord, handshake handshake) (bool, compat.Verdict, string, error) {
	version := handshake.version
	if version == "" && record.agentVersion.Valid {
		version = record.agentVersion.String
	}
	if s.version == "" || version == "" || version == s.version {
		return false, compat.Verdict{}, "", nil
	}
	if s.compat == nil {
		return false, compat.Verdict{}, ReasonVersionMismatch, nil
	}

	verdict, err := s.compat.Evaluate(ctx, compat.Use{AgentVersion: version})
	if err != nil {
		return false, compat.Verdict{}, "", err
	}
	if !verdict.Admitted() {
		return false, verdict, verdict.Reason, nil
	}
	return true, verdict, "", nil
}

func (s *Server) recordCompatibilityUse(ctx context.Context, record agentRecord, handshake handshake, pairing pairing) {
	if !pairing.compatibility || s.compat == nil {
		return
	}
	scope := record.cluster
	if scope == "" {
		scope = unknownScope
	}
	actor := handshake.agentID
	if actor == "" {
		actor = record.agentID
	}
	if err := s.compat.RecordAcceptedUse(ctx, pairing.verdict, actor, scope, handshake.action); err != nil {
		slog.Error("agentchannel: cannot append the compatibility use to the audit chain", "agent_id", actor, "error", err)
	}
}

func (s *Server) epochRefusal(seen int64, seenBefore bool) string {
	if s.epoch == nil || !s.epoch.Holds() {
		return ReasonEpochNotHeld
	}
	current := s.epoch.Value()
	if seen == 0 {
		if seenBefore {
			return ReasonEpochUnknown
		}
		return ""
	}
	if seen > current {
		return ReasonEpochStale
	}
	return ""
}

func readAgent(ctx context.Context, db *store.DB, engine store.Engine, serial string) (agentRecord, bool, error) {
	query := store.Bind(engine, `SELECT c.host_id, h.cluster_name, h.dns_name, c.agent_id, h.agent_id, h.state, c.revoked_at, h.revoked_at, h.last_seen_at, h.agent_version, c.not_after
FROM agent_certificate c JOIN host h ON h.host_id = c.host_id
WHERE c.serial = ?`)
	var record agentRecord
	err := db.SQL().QueryRowContext(ctx, query, serial).Scan(
		&record.hostID,
		&record.cluster,
		&record.hostname,
		&record.agentID,
		&record.hostedBy,
		&record.state,
		&record.certRevoked,
		&record.hostRevoked,
		&record.lastSeen,
		&record.agentVersion,
		&record.notAfter,
	)
	switch {
	case err == sql.ErrNoRows:
		return agentRecord{}, false, nil
	case err != nil:
		return agentRecord{}, false, fmt.Errorf("agentchannel: cannot read the agent certificate: %w", err)
	}
	record.notAfter = record.notAfter.UTC()
	return record, true, nil
}

func (s *Server) touchHost(ctx context.Context, hostID, agentID, version string) error {
	var query string
	var arguments []any
	if version == "" {
		query = store.Bind(s.engine, "UPDATE host SET last_seen_at = CURRENT_TIMESTAMP(6) WHERE host_id = ? AND agent_id = ?")
		arguments = []any{hostID, agentID}
	} else {
		query = store.Bind(s.engine, "UPDATE host SET last_seen_at = CURRENT_TIMESTAMP(6), agent_version = ? WHERE host_id = ? AND agent_id = ?")
		arguments = []any{version, hostID, agentID}
	}
	if _, err := s.db.SQL().ExecContext(ctx, query, arguments...); err != nil {
		return fmt.Errorf("agentchannel: cannot record the agent contact: %w", err)
	}
	return nil
}

func (s *Server) recordRefusal(ctx context.Context, handshake handshake, record agentRecord, reason string) {
	scope := record.cluster
	if scope == "" {
		scope = unknownScope
	}
	object := record.hostID
	if object == "" {
		object = unknownObject
	}
	_ = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           agentActor,
			Effective:       agentActor,
			Scope:           scope,
			Action:          handshake.action,
			ObjectType:      objectHost,
			ObjectID:        object,
			NewState:        stateRefused,
			ControllerEpoch: s.epochValue(),
			Detail: map[string]any{
				"reason":     reason,
				"agent_id":   handshake.agentID,
				"epoch_seen": handshake.epochSeen,
			},
		})
	})
}
