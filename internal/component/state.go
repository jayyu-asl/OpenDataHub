package component

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const StateMaintenance = "maintenance"

type RoleInstanceState struct {
	Cluster        string    `json:"cluster"`
	Host           string    `json:"host"`
	Definition     string    `json:"definition"`
	Role           string    `json:"role"`
	Instance       string    `json:"instance"`
	State          string    `json:"state"`
	ObservedState  string    `json:"observed_state"`
	EvidenceDigest string    `json:"evidence_digest"`
	OperationID    string    `json:"operation_id"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func roleState(operation adapter.Operation, observed string) string {
	if operation == adapter.OperationDrain && observed == effect.StateDrained {
		return StateMaintenance
	}
	return observed
}

func (s *Service) recordState(ctx context.Context, found deployment, operation adapter.Operation, instance, observed, evidence, operationID string) error {
	if s.db == nil {
		return nil
	}
	state := roleState(operation, observed)
	var query string
	switch s.db.Engine() {
	case store.EnginePostgres:
		query = `INSERT INTO role_instance_state (cluster_name, host_id, definition_id, definition_major, role, instance, state, observed_state, evidence_digest, operation_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (cluster_name, host_id, definition_id, definition_major, role, instance)
DO UPDATE SET state = EXCLUDED.state, observed_state = EXCLUDED.observed_state, evidence_digest = EXCLUDED.evidence_digest, operation_id = EXCLUDED.operation_id, updated_at = now()`
	default:
		query = `INSERT INTO role_instance_state (cluster_name, host_id, definition_id, definition_major, role, instance, state, observed_state, evidence_digest, operation_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE state = VALUES(state), observed_state = VALUES(observed_state), evidence_digest = VALUES(evidence_digest), operation_id = VALUES(operation_id), updated_at = CURRENT_TIMESTAMP(6)`
	}
	var reference any
	if operationID != "" {
		reference = operationID
	}
	_, err := s.db.SQL().ExecContext(ctx, store.Bind(s.db.Engine(), query),
		found.locator.Cluster, found.host.HostID, found.declaration.ID, definition.SupportedMajor,
		found.locator.Role, instance, state, observed, evidence, reference)
	return err
}

func (s *Service) State(ctx context.Context, locator Locator) (RoleInstanceState, error) {
	if s.db == nil {
		return RoleInstanceState{}, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonTargetUnbound})
	}
	found, err := s.deploy(ctx, locator)
	if err != nil {
		return RoleInstanceState{}, err
	}
	query := store.Bind(s.db.Engine(), `SELECT s.cluster_name, h.dns_name, s.definition_id, s.role, s.instance, s.state, s.observed_state, s.evidence_digest, s.operation_id, s.updated_at
FROM role_instance_state s JOIN host h ON h.host_id = s.host_id
WHERE s.cluster_name = ? AND s.host_id = ? AND s.definition_id = ? AND s.definition_major = ? AND s.role = ? AND s.instance = ?`)
	record := RoleInstanceState{}
	var operationID sql.NullString
	err = s.db.SQL().QueryRowContext(ctx, query,
		found.locator.Cluster, found.host.HostID, found.declaration.ID, definition.SupportedMajor,
		found.locator.Role, locator.Instance).Scan(&record.Cluster, &record.Host, &record.Definition, &record.Role, &record.Instance,
		&record.State, &record.ObservedState, &record.EvidenceDigest, &operationID, &record.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RoleInstanceState{}, api.Deny(api.CodeNotFound, map[string]string{
			"reason":     ReasonInstanceState,
			"definition": found.declaration.ID,
			"role":       found.locator.Role,
			"instance":   locator.Instance,
		})
	}
	if err != nil {
		return RoleInstanceState{}, err
	}
	record.OperationID = operationID.String
	return record, nil
}
