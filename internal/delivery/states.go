package delivery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

type State string

const (
	StateDownloaded        State = "downloaded"
	StateVerified          State = "verified"
	StateDistributedStaged State = "distributed_staged"
	StateSelectedActive    State = "selected_active"
	StateActuallyRunning   State = "actually_running"
	StateValidated         State = "validated"
)

var ErrUnknownState = errors.New("delivery: unknown activation state")

var activationStates = []State{
	StateDownloaded,
	StateVerified,
	StateDistributedStaged,
	StateSelectedActive,
	StateActuallyRunning,
	StateValidated,
}

var prerequisites = map[State]State{
	StateVerified:          StateDownloaded,
	StateDistributedStaged: StateVerified,
	StateSelectedActive:    StateDistributedStaged,
	StateActuallyRunning:   StateSelectedActive,
	StateValidated:         StateActuallyRunning,
}

func ParseState(name string) (State, error) {
	state := State(name)
	if !state.Admitted() {
		return "", fmt.Errorf("%w: %q", ErrUnknownState, name)
	}
	return state, nil
}

func (s *State) Scan(value any) error {
	var name string
	switch stored := value.(type) {
	case string:
		name = stored
	case []byte:
		name = string(stored)
	default:
		return fmt.Errorf("%w: cannot read a %T", ErrUnknownState, value)
	}
	state, err := ParseState(name)
	if err != nil {
		return err
	}
	*s = state
	return nil
}

func (s *State) UnmarshalJSON(data []byte) error {
	var name string
	if err := json.Unmarshal(data, &name); err != nil {
		return err
	}
	state, err := ParseState(name)
	if err != nil {
		return err
	}
	*s = state
	return nil
}

func (s State) Admitted() bool {
	for _, admitted := range activationStates {
		if admitted == s {
			return true
		}
	}
	return false
}

type Evidence struct {
	MediaRevision string        `json:"media_revision,omitempty"`
	Claim         string        `json:"claim,omitempty"`
	PayloadRoot   string        `json:"payload_root,omitempty"`
	Units         []RunningUnit `json:"units,omitempty"`
}

type RunningUnit struct {
	Unit      string `json:"unit"`
	ExecStart string `json:"exec_start"`
	Digest    string `json:"digest"`
	MainPID   string `json:"main_pid"`
}

type StateRecord struct {
	State     State     `json:"state"`
	ReachedAt time.Time `json:"reached_at"`
	ReachedBy string    `json:"reached_by"`
	Evidence  Evidence  `json:"evidence"`
}

type BundleState struct {
	BundleID         string        `json:"bundle_id"`
	Identity         string        `json:"identity"`
	PayloadRoot      string        `json:"payload_root"`
	Selected         bool          `json:"selected"`
	RecoveryRequired bool          `json:"recovery_required"`
	Retention        string        `json:"retention"`
	RetentionReason  string        `json:"retention_reason"`
	States           []StateRecord `json:"states"`
}

type Boundary struct {
	PayloadRoot              string   `json:"payload_root"`
	ConfigurationDirectories []string `json:"configuration_directories"`
	LogDirectories           []string `json:"log_directories"`
	HomeRoot                 string   `json:"home_root"`
	PlacedPaths              []string `json:"placed_paths"`
	NativeSchemaRollback     string   `json:"native_schema_rollback"`
	DataRollback             string   `json:"data_rollback"`
}

type Report struct {
	Host     string        `json:"host"`
	Bundles  []BundleState `json:"bundles"`
	Boundary Boundary      `json:"boundary"`
}

type TransitionInput struct {
	Cluster       string
	HostID        string
	BundleID      string
	State         State
	MediaRevision string
	Claim         string
	Principal     api.Principal
	CorrelationID string
}

type RecoveryInput struct {
	Cluster       string
	HostID        string
	BundleID      string
	Required      bool
	Principal     api.Principal
	CorrelationID string
}

func (s *Service) Transition(ctx context.Context, input TransitionInput) (BundleState, error) {
	if !input.State.Admitted() {
		return BundleState{}, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "state", "reason": ReasonUnknownState})
	}
	host, err := s.host(ctx, input.Cluster, input.HostID)
	if err != nil {
		return BundleState{}, err
	}
	reference, err := s.pinned.Resolve(input.BundleID)
	if err != nil {
		return BundleState{}, denial(err)
	}

	reached, err := s.reachedStates(ctx, host.HostID, input.BundleID)
	if err != nil {
		return BundleState{}, err
	}
	if required, ordered := prerequisites[input.State]; ordered && !reached[required] {
		return BundleState{}, api.Deny(api.CodeConflict, map[string]string{
			"reason":   ReasonStatePrerequisite,
			"state":    string(input.State),
			"requires": string(required),
		})
	}

	evidence := Evidence{PayloadRoot: reference.PayloadRoot}
	switch input.State {
	case StateDownloaded:
		entries, err := s.mediaEntries(reference.Directory)
		if err != nil || len(entries) == 0 {
			return BundleState{}, api.Deny(api.CodeConflict, map[string]string{
				"reason": distribution.CodeMediaDamaged,
				"bundle": input.BundleID,
			})
		}
		evidence.MediaRevision = input.MediaRevision
		evidence.Claim = input.Claim
	case StateVerified:
		entries, err := s.mediaEntries(reference.Directory)
		if err != nil {
			entries = nil
		}
		verification := s.verification
		verification.Media = distribution.Media{
			Revision: input.MediaRevision,
			Claim:    input.Claim,
			Bundles:  []distribution.MediaBundle{{ID: input.BundleID, Entries: entries}},
		}
		if _, err := distribution.VerifyRecorded(ctx, s.db, s.attribution(input.Cluster, input.Principal, input.CorrelationID), verification); err != nil {
			return BundleState{}, denial(err)
		}
		evidence.MediaRevision = input.MediaRevision
		evidence.Claim = input.Claim
	case StateDistributedStaged:
		present, err := s.payloadStaged(ctx, host, reference, s.transitionTarget(host, input.BundleID, input.State, input.Principal, input.CorrelationID))
		if err != nil {
			return BundleState{}, err
		}
		if !present {
			return BundleState{}, api.Deny(api.CodeConflict, map[string]string{
				"reason":       ReasonPayloadAbsent,
				"payload_root": reference.PayloadRoot,
			})
		}
	case StateSelectedActive:
	case StateActuallyRunning:
		units, err := s.observedRuntime(ctx, host, input.BundleID, s.transitionTarget(host, input.BundleID, input.State, input.Principal, input.CorrelationID))
		if err != nil {
			return BundleState{}, err
		}
		evidence.Units = units
	case StateValidated:
		units, err := s.recordedRuntime(ctx, host.HostID, input.BundleID)
		if err != nil {
			return BundleState{}, err
		}
		entries, err := s.mediaEntries(reference.Directory)
		if err != nil {
			entries = nil
		}
		observed := make([]distribution.Observed, 0, len(units))
		for _, unit := range units {
			observed = append(observed, distribution.Observed{Path: unit.ExecStart, Digest: unit.Digest})
		}
		verification := s.verification
		verification.Media = distribution.Media{Revision: input.MediaRevision, Claim: input.Claim}
		if err := distribution.VerifyRuntimeRecorded(ctx, s.db, s.attribution(input.Cluster, input.Principal, input.CorrelationID), verification, input.BundleID, entries, observed); err != nil {
			return BundleState{}, denial(err)
		}
		evidence.Units = units
	}

	if err := s.recordState(ctx, input, host.HostID, reference, evidence); err != nil {
		return BundleState{}, err
	}
	return s.bundle(ctx, host.HostID, input.BundleID)
}

func (s *Service) SetRecovery(ctx context.Context, input RecoveryInput) (BundleState, error) {
	host, err := s.host(ctx, input.Cluster, input.HostID)
	if err != nil {
		return BundleState{}, err
	}
	reference, err := s.pinned.Resolve(input.BundleID)
	if err != nil {
		return BundleState{}, denial(err)
	}
	if err := s.recordRecovery(ctx, input, host.HostID, reference); err != nil {
		return BundleState{}, err
	}
	return s.bundle(ctx, host.HostID, input.BundleID)
}

func (s *Service) transitionTarget(host inventory.Host, bundleID string, state State, principal api.Principal, correlationID string) adapter.Target {
	request := strconv.FormatUint(s.requests.Add(1), 10)
	return s.target(host, "bundle/"+bundleID+"/"+string(state)+"/"+request, principal, correlationID)
}

func (s *Service) Report(ctx context.Context, cluster, hostID string) (Report, error) {
	host, err := s.host(ctx, cluster, hostID)
	if err != nil {
		return Report{}, err
	}
	bundles, err := s.bundles(ctx, host.HostID)
	if err != nil {
		return Report{}, err
	}
	return Report{Host: host.DNSName, Bundles: bundles, Boundary: s.boundary()}, nil
}

func (s *Service) boundary() Boundary {
	placed := make([]string, 0, len(s.manifest.Bootstrap.Placements))
	for _, placement := range s.manifest.Bootstrap.Placements {
		placed = append(placed, placement.Destination)
	}
	return Boundary{
		PayloadRoot:              s.pinned.PayloadRoot,
		ConfigurationDirectories: s.manifest.ConfigurationDirectories(),
		LogDirectories:           s.manifest.LogDirectories(),
		HomeRoot:                 s.manifest.Roots.Home,
		PlacedPaths:              placed,
		NativeSchemaRollback:     RollbackNotEstablished,
		DataRollback:             RollbackNotEstablished,
	}
}

func (s *Service) bundle(ctx context.Context, hostID, bundleID string) (BundleState, error) {
	bundles, err := s.bundles(ctx, hostID)
	if err != nil {
		return BundleState{}, err
	}
	for _, bundle := range bundles {
		if bundle.BundleID == bundleID {
			return bundle, nil
		}
	}
	return BundleState{}, api.Deny(api.CodeNotFound, map[string]string{"reason": ReasonBundleNotRecorded, "bundle": bundleID})
}

func (s *Service) bundles(ctx context.Context, hostID string) ([]BundleState, error) {
	rows, err := s.db.SQL().QueryContext(ctx, s.db.Rebind(
		"SELECT activation_id, bundle_id, identity, selected, recovery_required FROM bundle_activation WHERE host_id = ? ORDER BY bundle_id"), hostID)
	if err != nil {
		return nil, fmt.Errorf("delivery: cannot read the bundle activations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type activation struct {
		id       string
		bundleID string
		identity string
		selected bool
		recovery bool
	}
	found := make([]activation, 0, 8)
	for rows.Next() {
		var record activation
		if err := rows.Scan(&record.id, &record.bundleID, &record.identity, &record.selected, &record.recovery); err != nil {
			return nil, fmt.Errorf("delivery: cannot read a bundle activation: %w", err)
		}
		found = append(found, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("delivery: cannot read the bundle activations: %w", err)
	}

	bundles := make([]BundleState, 0, len(found))
	for _, record := range found {
		states, err := s.states(ctx, record.id)
		if err != nil {
			return nil, err
		}
		reference, err := s.pinned.Resolve(record.bundleID)
		if err != nil {
			return nil, denial(err)
		}
		bundles = append(bundles, BundleState{
			BundleID:         record.bundleID,
			Identity:         record.identity,
			PayloadRoot:      reference.PayloadRoot,
			Selected:         record.selected,
			RecoveryRequired: record.recovery,
			Retention:        RetentionRetained,
			RetentionReason:  retentionReason(record.selected, record.recovery, states),
			States:           states,
		})
	}
	return bundles, nil
}

func retentionReason(selected, recovery bool, states []StateRecord) string {
	if selected {
		return RetentionSelected
	}
	if recovery {
		return RetentionRecovery
	}
	for _, record := range states {
		if record.State == StateSelectedActive {
			return RetentionPreviouslyActive
		}
	}
	return RetentionStaged
}

func (s *Service) states(ctx context.Context, activationID string) ([]StateRecord, error) {
	rows, err := s.db.SQL().QueryContext(ctx, s.db.Rebind(
		"SELECT state, reached_at, reached_by, evidence FROM bundle_activation_state WHERE activation_id = ?"), activationID)
	if err != nil {
		return nil, fmt.Errorf("delivery: cannot read the activation states: %w", err)
	}
	defer func() { _ = rows.Close() }()

	records := make([]StateRecord, 0, len(activationStates))
	for rows.Next() {
		var record StateRecord
		var evidence string
		if err := rows.Scan(&record.State, &record.ReachedAt, &record.ReachedBy, &evidence); err != nil {
			return nil, fmt.Errorf("delivery: cannot read an activation state: %w", err)
		}
		record.ReachedAt = record.ReachedAt.UTC()
		if err := json.Unmarshal([]byte(evidence), &record.Evidence); err != nil {
			return nil, fmt.Errorf("delivery: cannot decode the evidence of %s: %w", record.State, err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("delivery: cannot read the activation states: %w", err)
	}

	ordered := make([]StateRecord, 0, len(records))
	for _, state := range activationStates {
		for _, record := range records {
			if record.State == state {
				ordered = append(ordered, record)
			}
		}
	}
	return ordered, nil
}

func (s *Service) reachedStates(ctx context.Context, hostID, bundleID string) (map[State]bool, error) {
	rows, err := s.db.SQL().QueryContext(ctx, s.db.Rebind(
		"SELECT st.state FROM bundle_activation_state st JOIN bundle_activation a ON a.activation_id = st.activation_id WHERE a.host_id = ? AND a.bundle_id = ?"), hostID, bundleID)
	if err != nil {
		return nil, fmt.Errorf("delivery: cannot read the reached states: %w", err)
	}
	defer func() { _ = rows.Close() }()

	reached := map[State]bool{}
	for rows.Next() {
		var state State
		if err := rows.Scan(&state); err != nil {
			return nil, fmt.Errorf("delivery: cannot read a reached state: %w", err)
		}
		reached[state] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("delivery: cannot read the reached states: %w", err)
	}
	return reached, nil
}

func (s *Service) recordedRuntime(ctx context.Context, hostID, bundleID string) ([]RunningUnit, error) {
	rows, err := s.db.SQL().QueryContext(ctx, s.db.Rebind(
		"SELECT st.evidence FROM bundle_activation_state st JOIN bundle_activation a ON a.activation_id = st.activation_id WHERE a.host_id = ? AND a.bundle_id = ? AND st.state = ?"),
		hostID, bundleID, StateActuallyRunning)
	if err != nil {
		return nil, fmt.Errorf("delivery: cannot read the recorded runtime: %w", err)
	}
	defer func() { _ = rows.Close() }()

	if !rows.Next() {
		return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonStatePrerequisite, "state": string(StateValidated), "requires": string(StateActuallyRunning)})
	}
	var evidence string
	if err := rows.Scan(&evidence); err != nil {
		return nil, fmt.Errorf("delivery: cannot read the recorded runtime: %w", err)
	}
	var recorded Evidence
	if err := json.Unmarshal([]byte(evidence), &recorded); err != nil {
		return nil, fmt.Errorf("delivery: cannot decode the recorded runtime: %w", err)
	}
	if len(recorded.Units) == 0 {
		return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonUnitNotRunning, "bundle": bundleID})
	}
	return recorded.Units, nil
}

func (s *Service) recordState(ctx context.Context, input TransitionInput, hostID string, reference distribution.Reference, evidence Evidence) error {
	encoded, err := json.Marshal(evidence)
	if err != nil {
		return fmt.Errorf("delivery: cannot encode the evidence of %s: %w", input.State, err)
	}

	return s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		activationID, err := s.activation(ctx, tx, hostID, input.BundleID, reference.Identity)
		if err != nil {
			return err
		}
		if input.State == StateSelectedActive {
			query := store.Bind(s.db.Engine(), "UPDATE bundle_activation SET selected = ?, updated_at = CURRENT_TIMESTAMP(6) WHERE host_id = ?")
			if _, err := tx.ExecContext(ctx, query, false, hostID); err != nil {
				return fmt.Errorf("delivery: cannot clear the previous selection: %w", err)
			}
			query = store.Bind(s.db.Engine(), "UPDATE bundle_activation SET selected = ?, updated_at = CURRENT_TIMESTAMP(6) WHERE activation_id = ?")
			if _, err := tx.ExecContext(ctx, query, true, activationID); err != nil {
				return fmt.Errorf("delivery: cannot record the selection: %w", err)
			}
		}
		if err := s.state(ctx, tx, activationID, input.State, input.Principal.Identity, string(encoded)); err != nil {
			return err
		}
		return audit.Append(ctx, tx, s.db.Engine(), audit.Event{
			Actor:           input.Principal.Identity,
			Effective:       input.Principal.Effective,
			Scope:           input.Cluster,
			Action:          actionActivationState,
			ObjectType:      objectActivation,
			ObjectID:        activationID,
			NewState:        string(input.State),
			ControllerEpoch: s.epochValue(),
			CorrelationID:   input.CorrelationID,
			Detail: map[string]any{
				"host_id":   hostID,
				"bundle_id": input.BundleID,
				"identity":  reference.Identity,
				"state":     input.State,
				"evidence":  evidence,
			},
		})
	})
}

func (s *Service) recordRecovery(ctx context.Context, input RecoveryInput, hostID string, reference distribution.Reference) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		activationID, err := s.activation(ctx, tx, hostID, input.BundleID, reference.Identity)
		if err != nil {
			return err
		}
		query := store.Bind(s.db.Engine(), "UPDATE bundle_activation SET recovery_required = ?, updated_at = CURRENT_TIMESTAMP(6) WHERE activation_id = ?")
		if _, err := tx.ExecContext(ctx, query, input.Required, activationID); err != nil {
			return fmt.Errorf("delivery: cannot record the recovery requirement: %w", err)
		}
		return audit.Append(ctx, tx, s.db.Engine(), audit.Event{
			Actor:           input.Principal.Identity,
			Effective:       input.Principal.Effective,
			Scope:           input.Cluster,
			Action:          actionRecovery,
			ObjectType:      objectActivation,
			ObjectID:        activationID,
			NewState:        ReasonRecoveryRequired,
			ControllerEpoch: s.epochValue(),
			CorrelationID:   input.CorrelationID,
			Detail: map[string]any{
				"host_id":           hostID,
				"bundle_id":         input.BundleID,
				"recovery_required": input.Required,
			},
		})
	})
}

func (s *Service) activation(ctx context.Context, tx *sql.Tx, hostID, bundleID, identity string) (string, error) {
	var activationID string
	query := store.Bind(s.db.Engine(), "SELECT activation_id FROM bundle_activation WHERE host_id = ? AND bundle_id = ?")
	err := tx.QueryRowContext(ctx, query, hostID, bundleID).Scan(&activationID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		activationID, err = newID("activation")
		if err != nil {
			return "", err
		}
		insert := store.Bind(s.db.Engine(), "INSERT INTO bundle_activation (activation_id, host_id, bundle_id, identity, selected, recovery_required, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6))")
		if _, err := tx.ExecContext(ctx, insert, activationID, hostID, bundleID, identity, false, false); err != nil {
			return "", fmt.Errorf("delivery: cannot record the bundle activation: %w", err)
		}
		return activationID, nil
	case err != nil:
		return "", fmt.Errorf("delivery: cannot read the bundle activation: %w", err)
	}
	return activationID, nil
}

func (s *Service) state(ctx context.Context, tx *sql.Tx, activationID string, state State, reachedBy, evidence string) error {
	var recorded string
	query := store.Bind(s.db.Engine(), "SELECT state_id FROM bundle_activation_state WHERE activation_id = ? AND state = ?")
	err := tx.QueryRowContext(ctx, query, activationID, state).Scan(&recorded)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		stateID, err := newID("state")
		if err != nil {
			return err
		}
		insert := store.Bind(s.db.Engine(), "INSERT INTO bundle_activation_state (state_id, activation_id, state, reached_at, reached_by, evidence) VALUES (?, ?, ?, CURRENT_TIMESTAMP(6), ?, ?)")
		if _, err := tx.ExecContext(ctx, insert, stateID, activationID, state, reachedBy, evidence); err != nil {
			return fmt.Errorf("delivery: cannot record the state %s: %w", state, err)
		}
		return nil
	case err != nil:
		return fmt.Errorf("delivery: cannot read the state %s: %w", state, err)
	}

	update := store.Bind(s.db.Engine(), "UPDATE bundle_activation_state SET reached_at = CURRENT_TIMESTAMP(6), reached_by = ?, evidence = ? WHERE state_id = ?")
	if _, err := tx.ExecContext(ctx, update, reachedBy, evidence, recorded); err != nil {
		return fmt.Errorf("delivery: cannot record the state %s: %w", state, err)
	}
	return nil
}

func denial(err error) error {
	var refusal *distribution.Refusal
	if !errors.As(err, &refusal) {
		return err
	}
	return api.Deny(api.CodeConflict, map[string]string{"reason": refusal.Code, "component": "distribution"})
}

func trimSpace(value string) string {
	return strings.TrimSpace(value)
}
