package configuration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	ReportNone        = "none"
	ReportSatisfied   = "satisfied"
	ReportUnsatisfied = "unsatisfied"

	RestartNotSubmitted = "not_submitted"
	RestartNotRun       = "not_run"
	RestartSucceeded    = "succeeded"
)

type InstanceState struct {
	Instance            string            `json:"instance"`
	Host                string            `json:"host"`
	Version             int               `json:"version"`
	Desired             map[string]string `json:"desired"`
	Distributed         map[string]string `json:"distributed"`
	Effective           map[string]string `json:"effective"`
	Report              string            `json:"report"`
	PendingRestart      bool              `json:"pending_restart"`
	RestartState        string            `json:"restart_state"`
	EvidenceDigest      string            `json:"evidence_digest"`
	ChangeID            string            `json:"change_id"`
	DistributeOperation string            `json:"distribute_operation_id"`
	RestartOperation    string            `json:"restart_operation_id"`
	UpdatedAt           time.Time         `json:"updated_at"`
}

type States struct {
	Cluster        string          `json:"cluster"`
	Definition     string          `json:"definition"`
	Role           string          `json:"role"`
	Version        int             `json:"version"`
	PendingRestart bool            `json:"pending_restart"`
	Instances      []InstanceState `json:"instances"`
}

func effectiveOf(observed map[string]string, report string, pendingRestart bool) map[string]string {
	if report != ReportSatisfied || pendingRestart {
		return map[string]string{}
	}
	return observed
}

func desiredDigests(computed Computed) map[string]map[string]string {
	desired := map[string]map[string]string{}
	for _, file := range computed.Files {
		if desired[file.Instance] == nil {
			desired[file.Instance] = map[string]string{}
		}
		desired[file.Instance][file.Path] = file.Digest
	}
	return desired
}

func encodeDigests(digests map[string]string) (string, error) {
	if digests == nil {
		digests = map[string]string{}
	}
	encoded, err := json.Marshal(digests)
	if err != nil {
		return "", fmt.Errorf("configuration: cannot encode the file digests: %w", err)
	}
	return string(encoded), nil
}

func decodeDigests(document string) (map[string]string, error) {
	digests := map[string]string{}
	if err := json.Unmarshal([]byte(document), &digests); err != nil {
		return nil, fmt.Errorf("configuration: cannot decode the file digests: %w", err)
	}
	return digests, nil
}

func digestDigests(digests map[string]string) string {
	var builder []byte
	for _, path := range sortedKeys(digests) {
		builder = append(builder, path...)
		builder = append(builder, 0)
		builder = append(builder, digests[path]...)
		builder = append(builder, 0)
	}
	return digestOf(string(builder))
}

func (s *Service) recordDesired(ctx context.Context, tx *sql.Tx, change Change, computed Computed) error {
	desired := desiredDigests(computed)
	empty, err := encodeDigests(nil)
	if err != nil {
		return err
	}
	upsert := store.Bind(s.engine, s.upsertDesired())
	for _, file := range computed.Files {
		encoded, err := encodeDigests(desired[file.Instance])
		if err != nil {
			return err
		}
		hostID, err := s.hostIdentity(ctx, tx, change.Cluster, file.Host)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, upsert,
			change.Cluster, change.Definition, change.DefinitionMajor, change.Role, file.Instance, hostID,
			change.Version, encoded, empty, empty, ReportNone, false, change.ChangeID,
			change.OperationID, "", digestDigests(desired[file.Instance]), change.RecordedAt,
		); err != nil {
			return fmt.Errorf("configuration: cannot record the desired state: %w", err)
		}
	}
	return nil
}

func (s *Service) recordRestartOperation(ctx context.Context, change Change, operationID string) error {
	update := store.Bind(s.engine, `UPDATE configuration_instance_state SET restart_operation = ?, updated_at = ?
WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ?`)
	if _, err := s.db.SQL().ExecContext(ctx, update, operationID, s.now().UTC(),
		change.Cluster, change.Definition, change.DefinitionMajor, change.Role); err != nil {
		return fmt.Errorf("configuration: cannot record the restart operation: %w", err)
	}
	return nil
}

func (s *Service) States(ctx context.Context, cluster string, definitionID string, role string) (States, error) {
	query := store.Bind(s.engine, `SELECT s.instance, h.dns_name, s.version, s.desired, s.distributed, s.effective, s.report, s.pending_restart, s.change_id, s.distribute_operation, s.restart_operation, s.evidence_digest, s.updated_at
FROM configuration_instance_state s JOIN host h ON h.host_id = s.host_id
WHERE s.cluster_name = ? AND s.definition_id = ? AND s.definition_major = ? AND s.role = ?
ORDER BY s.instance`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster, definitionID, definition.SupportedMajor, role)
	if err != nil {
		return States{}, fmt.Errorf("configuration: cannot read the configuration states: %w", err)
	}
	defer func() { _ = rows.Close() }()

	states := States{Cluster: cluster, Definition: definitionID, Role: role, Instances: make([]InstanceState, 0)}
	for rows.Next() {
		var state InstanceState
		var desired, distributed, effective, changeID, distributeOperation, restartOperation string
		if err := rows.Scan(&state.Instance, &state.Host, &state.Version, &desired, &distributed, &effective,
			&state.Report, &state.PendingRestart, &changeID, &distributeOperation, &restartOperation,
			&state.EvidenceDigest, &state.UpdatedAt); err != nil {
			return States{}, fmt.Errorf("configuration: cannot read a configuration state: %w", err)
		}
		if state.Desired, err = decodeDigests(desired); err != nil {
			return States{}, err
		}
		if state.Distributed, err = decodeDigests(distributed); err != nil {
			return States{}, err
		}
		if state.Effective, err = decodeDigests(effective); err != nil {
			return States{}, err
		}
		state.ChangeID = changeID
		state.DistributeOperation = distributeOperation
		state.RestartOperation = restartOperation
		state.UpdatedAt = state.UpdatedAt.UTC()
		states.Instances = append(states.Instances, state)
	}
	if err := rows.Err(); err != nil {
		return States{}, fmt.Errorf("configuration: cannot read the configuration states: %w", err)
	}

	for index := range states.Instances {
		state := &states.Instances[index]
		if state.Version > states.Version {
			states.Version = state.Version
		}
		observed, err := s.restartObserved(ctx, role, state)
		if err != nil {
			return States{}, err
		}
		state.RestartState = observed
		if observed == RestartSucceeded && state.PendingRestart {
			if err := s.clearPending(ctx, cluster, definitionID, role, state.Instance); err != nil {
				return States{}, err
			}
			state.PendingRestart = false
		}
		if state.PendingRestart {
			states.PendingRestart = true
		}
	}
	return states, nil
}

func (s *Service) restartObserved(ctx context.Context, role string, state *InstanceState) (string, error) {
	if state.RestartOperation == "" {
		return RestartNotSubmitted, nil
	}
	query := store.Bind(s.engine, `SELECT t.state FROM target_intent t JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ? AND t.target_ref = ?`)
	var intent string
	err := s.db.SQL().QueryRowContext(ctx, query, state.RestartOperation, role+refSeparator+state.Host+refSeparator+state.Instance).Scan(&intent)
	if errors.Is(err, sql.ErrNoRows) {
		return RestartNotRun, nil
	}
	if err != nil {
		return "", fmt.Errorf("configuration: cannot read the restart intent: %w", err)
	}
	if intent == intentSucceeded {
		return RestartSucceeded, nil
	}
	return intent, nil
}

func (s *Service) clearPending(ctx context.Context, cluster, definitionID, role, instance string) error {
	update := store.Bind(s.engine, `UPDATE configuration_instance_state SET pending_restart = ?, updated_at = ?
WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ? AND instance = ?`)
	if _, err := s.db.SQL().ExecContext(ctx, update, false, s.now().UTC(),
		cluster, definitionID, definition.SupportedMajor, role, instance); err != nil {
		return fmt.Errorf("configuration: cannot clear the pending restart: %w", err)
	}
	return nil
}

func (s *Service) upsertDesired() string {
	if s.engine == store.EngineMySQL {
		return upsertDesiredMySQL
	}
	return upsertDesired
}
