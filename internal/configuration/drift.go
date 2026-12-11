package configuration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	DriftOpen     = "open"
	DriftRestored = "restored"
	DriftCleared  = "cleared"

	KindDriftRestore = operation.Kind(attempt.KindConfigurationDriftRestore)

	ReasonApprovalRequired = "approval_required"
	ReasonApprovalStale    = "approval_stale"
	ReasonDriftPending     = "drift_pending"
	ReasonDriftNotFound    = "drift_not_found"
	ReasonDriftNotOpen     = "drift_not_open"

	actionDriftRestore = "configuration_drift_restore"
	objectDrift        = "configuration_drift"
	stepDriftRestore   = "restore"
	driftPrefix        = "drf"

	driftColumns = `SELECT d.drift_id, d.cluster_name, d.definition_id, d.definition_major, d.role, d.instance, d.host_id, h.dns_name, d.path, d.version, d.expected_digest, d.observed_digest, d.state, d.change_id, d.detected_at, d.confirmed_by, d.confirmed_at, d.restore_operation, d.restored_at
FROM configuration_drift d JOIN host h ON h.host_id = d.host_id`

	upsertDrift = `INSERT INTO configuration_drift (drift_id, cluster_name, definition_id, definition_major, role, instance, host_id, path, version, expected_digest, observed_digest, state, change_id, detected_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (cluster_name, definition_id, definition_major, role, instance, path)
DO UPDATE SET host_id = EXCLUDED.host_id, version = EXCLUDED.version, expected_digest = EXCLUDED.expected_digest, observed_digest = EXCLUDED.observed_digest, state = EXCLUDED.state, change_id = EXCLUDED.change_id, detected_at = EXCLUDED.detected_at, confirmed_by = NULL, confirmed_at = NULL, restore_operation = NULL, restored_at = NULL`

	upsertDriftMySQL = `INSERT INTO configuration_drift (drift_id, cluster_name, definition_id, definition_major, role, instance, host_id, path, version, expected_digest, observed_digest, state, change_id, detected_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE host_id = VALUES(host_id), version = VALUES(version), expected_digest = VALUES(expected_digest), observed_digest = VALUES(observed_digest), state = VALUES(state), change_id = VALUES(change_id), detected_at = VALUES(detected_at), confirmed_by = NULL, confirmed_at = NULL, restore_operation = NULL, restored_at = NULL`
)

type Drift struct {
	DriftID          string     `json:"drift_id"`
	Cluster          string     `json:"cluster"`
	Definition       string     `json:"definition"`
	DefinitionMajor  int        `json:"definition_major"`
	Role             string     `json:"role"`
	Instance         string     `json:"instance"`
	Host             string     `json:"host"`
	Path             string     `json:"path"`
	Version          int        `json:"version"`
	ExpectedDigest   string     `json:"expected_digest"`
	ObservedDigest   string     `json:"observed_digest"`
	State            string     `json:"state"`
	ChangeID         string     `json:"change_id"`
	DetectedAt       time.Time  `json:"detected_at"`
	ConfirmedBy      string     `json:"confirmed_by"`
	ConfirmedAt      *time.Time `json:"confirmed_at" jsonschema:"nullable"`
	RestoreOperation string     `json:"restore_operation_id"`
	RestoredAt       *time.Time `json:"restored_at" jsonschema:"nullable"`

	hostID string
}

type DriftList struct {
	Drifts []Drift `json:"drifts"`
}

type DriftFile struct {
	Path           string `json:"path"`
	ExpectedDigest string `json:"expected_digest"`
	ObservedDigest string `json:"observed_digest"`
	State          string `json:"state"`
}

type DriftInstance struct {
	Instance string      `json:"instance"`
	Host     string      `json:"host"`
	Drifted  bool        `json:"drifted"`
	Files    []DriftFile `json:"files"`
}

type DriftReport struct {
	Cluster         string          `json:"cluster"`
	Definition      string          `json:"definition"`
	DefinitionMajor int             `json:"definition_major"`
	Role            string          `json:"role"`
	Version         int             `json:"version"`
	DetectedAt      time.Time       `json:"detected_at"`
	DriftedFiles    int             `json:"drifted_files"`
	Instances       []DriftInstance `json:"instances"`
}

type VerifyInput struct {
	Cluster       string
	Definition    string
	Role          string
	Actor         string
	Effective     string
	CorrelationID string
}

type RestoreInput struct {
	Cluster                string
	Definition             string
	Role                   string
	DriftID                string
	ApprovedObservedDigest string
	IdempotencyKey         string
	Actor                  string
	Effective              string
	CorrelationID          string
}

type Restore struct {
	OperationID string      `json:"operation_id"`
	Restored    Drift       `json:"drift"`
	Report      DriftReport `json:"report"`
}

type observedInstance struct {
	cluster         string
	definition      string
	definitionMajor int
	role            string
	instance        string
	host            string
	hostID          string
	version         int
	changeID        string
	expected        map[string]string
	observed        map[string]string
	evidence        string
	report          string
	pending         bool
}

func (s *Service) Verify(ctx context.Context, input VerifyInput) (DriftReport, error) {
	loaded, role, err := s.driftContext(ctx, input.Cluster, input.Definition, input.Role)
	if err != nil {
		return DriftReport{}, err
	}
	states, err := s.driftInstances(ctx, input.Cluster, loaded, role.Role)
	if err != nil {
		return DriftReport{}, err
	}
	if len(states) == 0 {
		return DriftReport{}, &Refusal{Reason: ReasonRoleNotPlaced, Role: role.Role}
	}
	hosts, err := s.driftHosts(ctx, states)
	if err != nil {
		return DriftReport{}, err
	}
	sessions, err := s.sessions(ctx, hosts, TargetRequest{
		Cluster:       input.Cluster,
		Operation:     placementLabel(),
		Actor:         input.Actor,
		Effective:     input.Effective,
		CorrelationID: input.CorrelationID,
	})
	if err != nil {
		return DriftReport{}, err
	}

	report := DriftReport{
		Cluster:         input.Cluster,
		Definition:      loaded.ID,
		DefinitionMajor: loaded.SchemaVersion,
		Role:            role.Role,
		DetectedAt:      s.now().UTC(),
		Instances:       make([]DriftInstance, 0, len(states)),
	}
	for _, state := range states {
		observed := state
		observed.observed = map[string]string{}
		observed.report = ReportNone
		for _, path := range sortedKeys(state.expected) {
			digest, refusal := sessions[state.hostID].observe(ctx, path)
			if refusal != nil {
				return DriftReport{}, api.Deny(api.CodeConflict, map[string]string{
					"reason":   ReasonEffectiveUnreadable,
					"host":     state.host,
					"instance": state.instance,
				})
			}
			observed.observed[path] = digest
		}
		if _, found := s.probe(loaded.ID, role.Role); found && s.observation != nil {
			observed.report = ReportUnsatisfied
			reading, err := s.observation(ctx, definition.Identity{ID: loaded.ID, Major: loaded.SchemaVersion}, loaded.ID, role.Role, state.instance, hosts[state.hostID])
			if err == nil && reading.Satisfies {
				observed.report = ReportSatisfied
			}
		}
		observed.evidence = digestOf(digestDigests(state.expected) + digestDigests(observed.observed))
		if err := s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			if err := s.recordDrift(ctx, tx, observed); err != nil {
				return err
			}
			return s.recordEffective(ctx, tx, input.Cluster, loaded, role.Role, observed)
		}); err != nil {
			return DriftReport{}, err
		}
		instance := DriftInstance{Instance: state.instance, Host: state.host, Files: make([]DriftFile, 0, len(state.expected))}
		for _, path := range sortedKeys(state.expected) {
			file := DriftFile{Path: path, ExpectedDigest: state.expected[path], ObservedDigest: observed.observed[path], State: DriftCleared}
			if file.ExpectedDigest != file.ObservedDigest {
				file.State = DriftOpen
				instance.Drifted = true
				report.DriftedFiles++
			}
			instance.Files = append(instance.Files, file)
		}
		report.Instances = append(report.Instances, instance)
	}
	return report, nil
}

func (s *Service) Drifts(ctx context.Context, cluster string, definitionID string, role string) (DriftList, error) {
	query := store.Bind(s.engine, driftColumns+` WHERE d.cluster_name = ? AND d.definition_id = ? AND d.definition_major = ? AND d.role = ?
ORDER BY d.instance, d.path`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster, definitionID, definition.SupportedMajor, role)
	if err != nil {
		return DriftList{}, fmt.Errorf("configuration: cannot read the drift: %w", err)
	}
	defer func() { _ = rows.Close() }()

	drifts := DriftList{Drifts: make([]Drift, 0)}
	for rows.Next() {
		drift, err := scanDrift(rows)
		if err != nil {
			return DriftList{}, err
		}
		drifts.Drifts = append(drifts.Drifts, drift)
	}
	if err := rows.Err(); err != nil {
		return DriftList{}, fmt.Errorf("configuration: cannot read the drift: %w", err)
	}
	return drifts, nil
}

func (s *Service) Restore(ctx context.Context, input RestoreInput) (Restore, error) {
	if s.attempts == nil || s.manifest == nil || s.operations == nil {
		return Restore{}, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonOperationUnavailable})
	}
	loaded, role, err := s.driftContext(ctx, input.Cluster, input.Definition, input.Role)
	if err != nil {
		return Restore{}, err
	}
	drift, err := s.driftOf(ctx, input.Cluster, loaded, role.Role, input.DriftID)
	if err != nil {
		return Restore{}, err
	}
	if drift.State != DriftOpen {
		return Restore{}, &Refusal{Reason: ReasonDriftNotOpen, Role: role.Role, Instance: drift.Instance, Params: map[string]string{"state": drift.State}}
	}
	if strings.TrimSpace(input.ApprovedObservedDigest) == "" {
		return Restore{}, &Refusal{
			Reason:   ReasonApprovalRequired,
			Role:     role.Role,
			Instance: drift.Instance,
			Key:      drift.Path,
			Params:   map[string]string{"drift": drift.DriftID},
		}
	}
	if strings.TrimSpace(input.IdempotencyKey) == "" {
		return Restore{}, &Refusal{Reason: ReasonIdempotencyKeyRequired}
	}

	file, err := s.approvedFile(ctx, drift)
	if err != nil {
		return Restore{}, err
	}
	session, err := s.driftSession(ctx, input.Cluster, drift, input)
	if err != nil {
		return Restore{}, err
	}

	seen, refusal := session.observe(ctx, drift.Path)
	if refusal != nil {
		return Restore{}, api.Deny(api.CodeConflict, map[string]string{
			"reason":   ReasonEffectiveUnreadable,
			"host":     drift.Host,
			"instance": drift.Instance,
		})
	}
	if seen != drift.ObservedDigest {
		if err := s.recordObservation(ctx, drift, seen); err != nil {
			return Restore{}, err
		}
		if seen == drift.ExpectedDigest {
			return s.settledRestore(ctx, input, drift, "", seen)
		}
		return Restore{}, &Refusal{
			Reason:   ReasonApprovalStale,
			Role:     role.Role,
			Instance: drift.Instance,
			Key:      drift.Path,
			Params:   map[string]string{"approved": input.ApprovedObservedDigest, "observed": seen},
		}
	}
	if seen != input.ApprovedObservedDigest {
		return Restore{}, &Refusal{
			Reason:   ReasonApprovalStale,
			Role:     role.Role,
			Instance: drift.Instance,
			Key:      drift.Path,
			Params:   map[string]string{"approved": input.ApprovedObservedDigest, "observed": seen},
		}
	}

	submitted, err := s.operations.Submit(ctx, operation.Submission{
		Scope:          input.Cluster,
		IdempotencyKey: input.IdempotencyKey,
		Kind:           KindDriftRestore,
		Plan:           RestorePlan(role.Role, drift.Instance, drift.Host),
		Actor:          input.Actor,
		Effective:      input.Effective,
		CorrelationID:  input.CorrelationID,
	})
	if err != nil {
		return Restore{}, err
	}

	claimed, err := s.attempts.ClaimManaged(ctx, attempt.ManagedClaimInput{
		Holder:      attempt.HolderManager,
		Host:        drift.Host,
		OperationID: submitted.Operation.ID,
	})
	if err != nil {
		return Restore{}, err
	}
	if !claimed.HasWork {
		return Restore{}, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonOperationUnavailable, "host": drift.Host})
	}

	placed, restoreRefusal := session.place(ctx, drift.Definition, drift.Role, file)
	result := attempt.ResultInput{
		AgentID:       attempt.HolderManager,
		AttemptID:     claimed.AttemptID,
		Fence:         claimed.Fence,
		CorrelationID: input.CorrelationID,
		Source:        attempt.SourceManager,
		Probe:         claimed.Probe,
	}
	if restoreRefusal != nil {
		result.Outcome = effect.OutcomeFailed
		result.RefusalKind = restoreRefusal.RefusalKind
		result.Reason = restoreRefusal.Reason
		result.Command = restoreRefusal.Command
		result.Operation = claimed.Instance
	} else {
		result.Outcome = effect.OutcomeObserved
		result.ObservedState = effect.StatePresent
		result.Observation = &observation.Observation{
			Operation:      string(adapter.OperationConfigure),
			Probe:          claimed.Probe,
			ObservedState:  effect.StatePresent,
			Satisfies:      true,
			EvidenceDigest: digestOf(drift.ExpectedDigest + drift.ObservedDigest),
		}
	}
	decision, err := s.attempts.Result(ctx, result)
	if err != nil {
		return Restore{}, err
	}
	if !decision.Accepted {
		return Restore{}, api.Deny(api.CodeConflict, map[string]string{"reason": decision.Reason, "host": drift.Host})
	}
	if restoreRefusal != nil {
		return Restore{}, api.Deny(api.CodeConflict, map[string]string{"reason": restoreRefusal.Reason, "host": drift.Host})
	}
	if placed != drift.ExpectedDigest {
		if err := s.recordObservation(ctx, drift, placed); err != nil {
			return Restore{}, err
		}
		return Restore{}, api.Deny(api.CodeConflict, map[string]string{
			"reason":   ReasonEffectiveUnreadable,
			"host":     drift.Host,
			"instance": drift.Instance,
		})
	}
	return s.settledRestore(ctx, input, drift, submitted.Operation.ID, placed)
}

func RestorePlan(role string, instance string, host string) operation.Plan {
	return operation.Plan{Steps: []operation.Step{{Name: stepDriftRestore, Targets: []operation.Target{{
		Ref:          role + refSeparator + host + refSeparator + instance,
		DesiredState: effect.StatePresent,
		Probe:        operation.ProbePathPresent,
		EffectClass:  operation.EffectSafelyRetransmittable,
	}}}}}
}

func (s *Service) settledRestore(ctx context.Context, input RestoreInput, drift Drift, operationID string, observed string) (Restore, error) {
	restored := drift
	restored.ObservedDigest = observed
	if operationID != "" {
		now := s.now().UTC()
		restored.State = DriftRestored
		restored.ConfirmedBy = input.Actor
		restored.ConfirmedAt = &now
		restored.RestoreOperation = operationID
		restored.RestoredAt = &now
		if err := s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			update := store.Bind(s.engine, `UPDATE configuration_drift SET state = ?, observed_digest = ?, confirmed_by = ?, confirmed_at = ?, restore_operation = ?, restored_at = ?
WHERE drift_id = ?`)
			if _, err := tx.ExecContext(ctx, update, DriftRestored, restored.ObservedDigest, restored.ConfirmedBy, now, restored.RestoreOperation, now, restored.DriftID); err != nil {
				return fmt.Errorf("configuration: cannot record the drift restore: %w", err)
			}
			return audit.Append(ctx, tx, s.engine, s.restoreEvent(input, restored))
		}); err != nil {
			return Restore{}, err
		}
	}
	report, err := s.Verify(ctx, VerifyInput{
		Cluster:       input.Cluster,
		Definition:    input.Definition,
		Role:          input.Role,
		Actor:         input.Actor,
		Effective:     input.Effective,
		CorrelationID: input.CorrelationID,
	})
	if err != nil {
		return Restore{}, err
	}
	read, err := s.driftOf(ctx, input.Cluster, definition.Definition{ID: drift.Definition, SchemaVersion: drift.DefinitionMajor}, drift.Role, drift.DriftID)
	if err != nil {
		return Restore{}, err
	}
	return Restore{OperationID: operationID, Restored: read, Report: report}, nil
}

func (s *Service) recordObservation(ctx context.Context, drift Drift, observed string) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return s.recordDrift(ctx, tx, observedInstance{
			cluster:         drift.Cluster,
			definition:      drift.Definition,
			definitionMajor: drift.DefinitionMajor,
			role:            drift.Role,
			instance:        drift.Instance,
			host:            drift.Host,
			hostID:          drift.hostID,
			version:         drift.Version,
			changeID:        drift.ChangeID,
			expected:        map[string]string{drift.Path: drift.ExpectedDigest},
			observed:        map[string]string{drift.Path: observed},
		})
	})
}

func (s *Service) recordDrift(ctx context.Context, tx *sql.Tx, state observedInstance) error {
	upsert := store.Bind(s.engine, s.upsertDriftStatement())
	clear := store.Bind(s.engine, `UPDATE configuration_drift SET state = ?, observed_digest = ?, detected_at = ?, restored_at = ?
WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ? AND instance = ? AND path = ? AND state = ?`)
	now := s.now().UTC()
	for _, path := range sortedKeys(state.expected) {
		expected, observed := state.expected[path], state.observed[path]
		if expected == observed {
			if _, err := tx.ExecContext(ctx, clear, DriftCleared, observed, now, now,
				state.cluster, state.definition, state.definitionMajor, state.role, state.instance, path, DriftOpen,
			); err != nil {
				return fmt.Errorf("configuration: cannot clear the drift: %w", err)
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, upsert,
			newDriftID(), state.cluster, state.definition, state.definitionMajor, state.role, state.instance,
			state.hostID, path, state.version, expected, observed, DriftOpen, state.changeID, now,
		); err != nil {
			return fmt.Errorf("configuration: cannot record the drift: %w", err)
		}
	}
	return nil
}

func (s *Service) recordEffective(ctx context.Context, tx *sql.Tx, cluster string, loaded definition.Definition, role string, state observedInstance) error {
	effective, err := encodeDigests(effectiveOf(state.observed, state.report, state.pending))
	if err != nil {
		return err
	}
	update := store.Bind(s.engine, `UPDATE configuration_instance_state SET effective = ?, report = ?, evidence_digest = ?, updated_at = ?
WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ? AND instance = ?`)
	if _, err := tx.ExecContext(ctx, update, effective, state.report, state.evidence, s.now().UTC(),
		cluster, loaded.ID, loaded.SchemaVersion, role, state.instance); err != nil {
		return fmt.Errorf("configuration: cannot record the observed state: %w", err)
	}
	return nil
}

func (s *Service) driftOf(ctx context.Context, cluster string, loaded definition.Definition, role string, driftID string) (Drift, error) {
	query := store.Bind(s.engine, driftColumns+` WHERE d.drift_id = ? AND d.cluster_name = ? AND d.definition_id = ? AND d.definition_major = ? AND d.role = ?`)
	drift, err := scanDrift(s.db.SQL().QueryRowContext(ctx, query, driftID, cluster, loaded.ID, loaded.SchemaVersion, role))
	if errors.Is(err, sql.ErrNoRows) {
		return Drift{}, &Refusal{Reason: ReasonDriftNotFound, Role: role, Params: map[string]string{"drift": driftID}}
	}
	if err != nil {
		return Drift{}, err
	}
	return drift, nil
}

func (s *Service) openDrift(ctx context.Context, cluster string, definitionID string, role string) (Drift, bool, error) {
	query := store.Bind(s.engine, driftColumns+` WHERE d.cluster_name = ? AND d.definition_id = ? AND d.definition_major = ? AND d.role = ? AND d.state = ?
ORDER BY d.instance, d.path`)
	drift, err := scanDrift(s.db.SQL().QueryRowContext(ctx, query, cluster, definitionID, definition.SupportedMajor, role, DriftOpen))
	if errors.Is(err, sql.ErrNoRows) {
		return Drift{}, false, nil
	}
	if err != nil {
		return Drift{}, false, err
	}
	return drift, true, nil
}

func (s *Service) driftContext(ctx context.Context, cluster string, definitionID string, role string) (definition.Definition, definition.Role, error) {
	if strings.TrimSpace(cluster) == "" {
		return definition.Definition{}, definition.Role{}, &Refusal{Reason: ReasonClusterRequired}
	}
	loaded, declared, _, err := s.roleContext(ctx, definitionID, role)
	if err != nil {
		return definition.Definition{}, definition.Role{}, err
	}
	return loaded, declared, nil
}

func (s *Service) driftInstances(ctx context.Context, cluster string, loaded definition.Definition, role string) ([]observedInstance, error) {
	query := store.Bind(s.engine, `SELECT s.instance, s.host_id, h.dns_name, s.version, s.distributed, s.change_id, s.pending_restart FROM configuration_instance_state s JOIN host h ON h.host_id = s.host_id
WHERE s.cluster_name = ? AND s.definition_id = ? AND s.definition_major = ? AND s.role = ? ORDER BY s.instance`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster, loaded.ID, loaded.SchemaVersion, role)
	if err != nil {
		return nil, fmt.Errorf("configuration: cannot read the configuration states: %w", err)
	}
	defer func() { _ = rows.Close() }()

	states := make([]observedInstance, 0)
	for rows.Next() {
		state := observedInstance{cluster: cluster, definition: loaded.ID, definitionMajor: loaded.SchemaVersion, role: role}
		var distributed, changeID string
		if err := rows.Scan(&state.instance, &state.hostID, &state.host, &state.version, &distributed, &changeID, &state.pending); err != nil {
			return nil, fmt.Errorf("configuration: cannot read a configuration state: %w", err)
		}
		if state.expected, err = decodeDigests(distributed); err != nil {
			return nil, err
		}
		state.changeID = changeID
		states = append(states, state)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("configuration: cannot read the configuration states: %w", err)
	}
	return states, nil
}

func (s *Service) driftHosts(ctx context.Context, states []observedInstance) (map[string]inventory.Host, error) {
	if s.inventory == nil {
		return nil, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonHostsUnavailable})
	}
	placed, err := s.inventory.ListHosts(ctx, states[0].cluster)
	if err != nil {
		return nil, err
	}
	hosts := map[string]inventory.Host{}
	for _, state := range states {
		for _, host := range placed {
			if host.HostID == state.hostID {
				hosts[host.HostID] = host
			}
		}
		if _, found := hosts[state.hostID]; !found {
			return nil, api.Deny(api.CodePreconditionFailed, map[string]string{"reason": ReasonHostNotPlaced, "host": state.host})
		}
	}
	return hosts, nil
}

func (s *Service) driftSession(ctx context.Context, cluster string, drift Drift, input RestoreInput) (*session, error) {
	hosts, err := s.driftHosts(ctx, []observedInstance{{instance: drift.Instance, host: drift.Host, hostID: drift.hostID, cluster: cluster}})
	if err != nil {
		return nil, err
	}
	sessions, err := s.sessions(ctx, hosts, TargetRequest{
		Cluster:       cluster,
		Operation:     placementLabel(),
		Actor:         input.Actor,
		Effective:     input.Effective,
		CorrelationID: input.CorrelationID,
	})
	if err != nil {
		return nil, err
	}
	return sessions[drift.hostID], nil
}

func (s *Service) approvedFile(ctx context.Context, drift Drift) (RenderedFile, error) {
	query := store.Bind(s.engine, `SELECT instance, host, path, file_mode, file_owner, file_group, digest, content
FROM configuration_change_file WHERE change_id = ? AND instance = ? AND path = ?`)
	file := RenderedFile{}
	err := s.db.SQL().QueryRowContext(ctx, query, drift.ChangeID, drift.Instance, drift.Path).Scan(
		&file.Instance, &file.Host, &file.Path, &file.Mode, &file.Owner, &file.Group, &file.Digest, &file.Content,
	)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return RenderedFile{}, &Refusal{Reason: ReasonChangeNotFound, Role: drift.Role, Instance: drift.Instance, Key: drift.Path}
	case err != nil:
		return RenderedFile{}, fmt.Errorf("configuration: cannot read the approved file: %w", err)
	}
	return file, nil
}

func (s *Service) restoreEvent(input RestoreInput, restored Drift) audit.Event {
	epoch := int64(0)
	if s.epoch != nil {
		epoch = s.epoch.Value()
	}
	return audit.Event{
		Actor:           restored.ConfirmedBy,
		Effective:       input.Effective,
		Scope:           restored.Cluster,
		Action:          actionDriftRestore,
		ObjectType:      objectDrift,
		ObjectID:        restored.DriftID,
		PrevState:       DriftOpen,
		NewState:        DriftRestored,
		ControllerEpoch: epoch,
		Detail: map[string]any{
			"definition":       restored.Definition,
			"definition_major": restored.DefinitionMajor,
			"role":             restored.Role,
			"instance":         restored.Instance,
			"host":             restored.Host,
			"path":             restored.Path,
			"version":          restored.Version,
			"expected_digest":  restored.ExpectedDigest,
			"confirmed_digest": input.ApprovedObservedDigest,
			"observed_digest":  restored.ObservedDigest,
			"operation_id":     restored.RestoreOperation,
		},
	}
}

func scanDrift(row rowScanner) (Drift, error) {
	var drift Drift
	var confirmedBy, restoreOperation sql.NullString
	var confirmedAt, restoredAt sql.NullTime
	if err := row.Scan(
		&drift.DriftID, &drift.Cluster, &drift.Definition, &drift.DefinitionMajor, &drift.Role, &drift.Instance,
		&drift.hostID, &drift.Host, &drift.Path, &drift.Version, &drift.ExpectedDigest, &drift.ObservedDigest, &drift.State,
		&drift.ChangeID, &drift.DetectedAt, &confirmedBy, &confirmedAt, &restoreOperation, &restoredAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Drift{}, err
		}
		return Drift{}, fmt.Errorf("configuration: cannot read a drift record: %w", err)
	}
	drift.DetectedAt = drift.DetectedAt.UTC()
	if confirmedBy.Valid {
		drift.ConfirmedBy = confirmedBy.String
	}
	if confirmedAt.Valid {
		moment := confirmedAt.Time.UTC()
		drift.ConfirmedAt = &moment
	}
	if restoreOperation.Valid {
		drift.RestoreOperation = restoreOperation.String
	}
	if restoredAt.Valid {
		moment := restoredAt.Time.UTC()
		drift.RestoredAt = &moment
	}
	return drift, nil
}

func (s *Service) upsertDriftStatement() string {
	if s.engine == store.EngineMySQL {
		return upsertDriftMySQL
	}
	return upsertDrift
}

func newDriftID() string {
	return driftPrefix + "-" + newID()
}
