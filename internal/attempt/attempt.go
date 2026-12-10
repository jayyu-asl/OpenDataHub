package attempt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	AttemptIssued         = "issued"
	AttemptAcked          = "acked"
	AttemptResultReceived = "result_received"
	AttemptAbandoned      = "abandoned"
	AttemptSuperseded     = "superseded"

	IntentClaimed     = "claimed"
	IntentExecuting   = "executing"
	IntentCompleted   = "completed"
	IntentFailed      = "failed"
	IntentUnresolved  = "unresolved"
	IntentCancelling  = "cancelling"
	IntentCancelled   = "cancelled"
	IntentNotRunState = "not_run"

	StateRunning    = "running"
	StateCancelling = "cancelling"
	StateBlocked    = "blocked"

	DecisionRetry           = "retry"
	DecisionAcceptFailed    = "accept_failed"
	DecisionAcceptCancelled = "accept_cancelled"

	ReasonEpochNotHeld    = "epoch_not_held"
	ReasonAgentUnknown    = "agent_unknown"
	ReasonUnknownAttempt  = "unknown_attempt"
	ReasonAuthorityLost   = "authority_lost"
	ReasonAlreadyRecorded = "already_recorded"
	ReasonStaleFence      = "stale_fence"
	ReasonInvalidResult   = "invalid_result"
	ReasonNeverStarted    = "never_started"
	ReasonStepBlocked     = "step_blocked"
	ReasonNoObservation   = "no_observation"
	ReasonStopNotObserved = "stop_not_observed"
	ReasonEvidenceEvicted = "evidence_evicted"

	KindHostBootstrap             = "host_bootstrap"
	KindHostRolePreparation       = "host_role_preparation"
	KindOfflineInstall            = "offline_install"
	KindConfigurationChange       = "configuration_change"
	KindConfigurationDriftRestore = "configuration_drift_restore"
	KindComponentOperation        = "component_operation"
	KindAgentCommand              = "agent_command"
	HolderManager                 = "manager"

	SourceAgent   = "agent"
	SourceManager = "manager"

	actionAttemptIssue      = "attempt_issue"
	actionIntentCompleted   = "intent_completed"
	actionIntentFailed      = "intent_failed"
	actionIntentCancelled   = "intent_cancelled"
	actionCancelUnconfirmed = "cancel_unconfirmed"
	actionCancelRequested   = "cancel_requested"
	actionRetryScheduled    = "retry_scheduled"
	actionOperationCancel   = "operation_cancel"
	actionOperatorDecision  = "operator_decision"
	actionLeaseExpired      = "lease_expired"
	actionStaleResult       = "stale_result"
	actionAttemptAbandoned  = "attempt_abandoned"

	objectAttempt   = "attempt"
	objectIntent    = "target_intent"
	objectOperation = "operation"

	auditActor = "manager"

	DefaultLease       = 60 * time.Second
	DefaultRetryMax    = 2
	observeFirstBudget = 2
	sweepBatch         = 32
	idBytes            = 16
)

var (
	ErrNoDatabase = errors.New("attempt: the management database is not open")
	ErrNoEpoch    = errors.New("attempt: the controller epoch authority is not available")
)

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

type Options struct {
	DB         *store.DB
	Epoch      EpochAuthority
	Lease      time.Duration
	RetryMax   int
	Derivation privilege.Derivation
	Privileges PrivilegeRecorder
}

type Manager struct {
	db         *store.DB
	engine     store.Engine
	epoch      EpochAuthority
	lease      time.Duration
	retryMax   int
	derivation privilege.Derivation
	privileges PrivilegeRecorder

	selectClaimable string
	selectManaged   string
	claimIntent     string
	readWatermark   string
	writeWatermark  string
}

type ClaimInput struct {
	AgentID string
	Host    string
}

type ManagedClaimInput struct {
	Holder      string
	Host        string
	OperationID string
}

type ManagedClaimed struct {
	HasWork         bool
	Reason          string
	AttemptID       string
	IntentID        string
	OperationID     string
	Step            string
	TargetRef       string
	Service         string
	Host            string
	Instance        string
	Probe           string
	DesiredState    string
	EffectClass     string
	Fence           int64
	LeaseExpiresAt  time.Time
	CancelRequested bool
}

type Claimed struct {
	HasWork         bool
	Reason          string
	AttemptID       string
	IntentID        string
	TargetRef       string
	Probe           string
	EffectClass     string
	Effect          effect.TypedEffect
	Fence           int64
	LeaseExpiresAt  time.Time
	CancelRequested bool
}

type Decision struct {
	Accepted bool
	Reason   string
}

type Renewal struct {
	Accepted        bool
	LeaseExpiresAt  time.Time
	Reason          string
	CancelRequested bool
}

type ResultInput struct {
	AgentID             string
	AttemptID           string
	Fence               int64
	Outcome             string
	RefusalKind         string
	Probe               string
	ObservedState       string
	Observation         *observation.Observation
	MissingPrivileges   []string
	EffectivePrivileges []string
	Operation           string
	Command             string
	MissingList         string
	ExitStatus          int32
	Stdout              []byte
	Stderr              []byte
	StdoutTruncated     bool
	StderrTruncated     bool
	EvictedThroughSeq   uint64
	CorrelationID       string
	Source              string
	Reason              string
}

type EffectivePrivileges struct {
	Host          string
	State         string
	Granted       []string
	AgentID       string
	Scope         string
	CorrelationID string
}

type PrivilegeRecorder interface {
	Record(ctx context.Context, tx *sql.Tx, read EffectivePrivileges) error
}

type claimRequest struct {
	holder  string
	host    string
	query   string
	args    []any
	derive  func(*Manager, intentRow) (effect.TypedEffect, bool)
	subject string
}

type claimOutcome struct {
	hasWork        bool
	reason         string
	intent         intentRow
	attemptID      string
	effect         effect.TypedEffect
	fence          int64
	leaseExpiresAt time.Time
}

const claimableSelect = `SELECT t.intent_id, t.step_id, s.operation_id, s.name, o.scope, o.state, t.target_ref, t.service, t.host, t.desired_state, t.success_probe, t.effect_class, t.state, t.fence, t.retry_count, t.cancel_requested_at, t.command, t.stdin,
       CASE WHEN t.state = 'unresolved' AND t.effect_class = 'observe_first' AND t.retry_count = 0 THEN 1 ELSE 0 END AS probe_only
FROM target_intent t
JOIN operation_step s ON s.step_id = t.step_id
JOIN operation o ON o.operation_id = s.operation_id
WHERE (t.state = 'not_run'
       OR (t.state = 'unresolved' AND (
             (t.effect_class = 'safely_retransmittable' AND t.retry_count < ?)
          OR (t.effect_class = 'observe_first' AND t.retry_count < ?))))
  AND (t.lease_expires_at IS NULL OR t.lease_expires_at < CURRENT_TIMESTAMP(6))
  AND t.host = ?
  AND o.state IN ('approved', 'running', 'unresolved')`

func ManagedKind(kind string) bool {
	return kind == KindHostBootstrap || kind == KindHostRolePreparation || kind == KindOfflineInstall || kind == KindComponentOperation || kind == KindConfigurationChange || kind == KindConfigurationDriftRestore
}

func managedKinds() string {
	return "'" + KindHostBootstrap + "', '" + KindHostRolePreparation + "', '" + KindOfflineInstall + "', '" + KindComponentOperation + "', '" + KindConfigurationChange + "', '" + KindConfigurationDriftRestore + "'"
}

type intentRow struct {
	intentID        string
	stepID          string
	operationID     string
	stepName        string
	scope           string
	operationState  string
	targetRef       string
	service         string
	host            string
	desiredState    string
	probe           string
	effectClass     string
	state           string
	fence           int64
	holder          sql.NullString
	retryCount      int
	cancelRequested sql.NullTime
	command         sql.NullString
	stdin           sql.NullString
	probeOnly       bool
}

func New(opts Options) (*Manager, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.Epoch == nil {
		return nil, ErrNoEpoch
	}
	lease := opts.Lease
	if lease <= 0 {
		lease = DefaultLease
	}
	retryMax := opts.RetryMax
	if retryMax <= 0 {
		retryMax = DefaultRetryMax
	}

	manager := &Manager{db: opts.DB, engine: opts.DB.Engine(), epoch: opts.Epoch, lease: lease, retryMax: retryMax, derivation: opts.Derivation, privileges: opts.Privileges}
	manager.selectClaimable = store.Bind(manager.engine, claimableSelect+`
  AND o.kind NOT IN (`+managedKinds()+`)
ORDER BY t.intent_id
LIMIT 1
FOR UPDATE OF t SKIP LOCKED`)
	manager.selectManaged = store.Bind(manager.engine, claimableSelect+`
  AND o.operation_id = ?
  AND o.kind IN (`+managedKinds()+`)
ORDER BY s.ordinal, t.intent_id
LIMIT 1
FOR UPDATE OF t SKIP LOCKED`)
	manager.claimIntent = store.Bind(manager.engine, `UPDATE target_intent
SET retry_count = retry_count + CASE WHEN state = 'unresolved' THEN 1 ELSE 0 END, state = 'claimed', fence = fence + 1, holder = ?, heartbeat_at = CURRENT_TIMESTAMP(6), lease_expires_at = `+manager.leaseExpression()+`, attempt_count = attempt_count + 1
WHERE intent_id = ?
  AND state IN ('not_run', 'unresolved')
  AND (lease_expires_at IS NULL OR lease_expires_at < CURRENT_TIMESTAMP(6))`)
	manager.readWatermark = store.Bind(manager.engine, "SELECT evicted_through_seq FROM agent_watermark WHERE agent_id = ?")
	watermark := "INSERT INTO agent_watermark (agent_id, evicted_through_seq, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP(6))"
	if manager.engine == store.EngineMySQL {
		watermark += " ON DUPLICATE KEY UPDATE evicted_through_seq = VALUES(evicted_through_seq), updated_at = CURRENT_TIMESTAMP(6)"
	} else {
		watermark += " ON CONFLICT (agent_id) DO UPDATE SET evicted_through_seq = EXCLUDED.evicted_through_seq, updated_at = CURRENT_TIMESTAMP(6)"
	}
	manager.writeWatermark = store.Bind(manager.engine, watermark)
	return manager, nil
}

func (m *Manager) Claim(ctx context.Context, input ClaimInput) (Claimed, error) {
	agentID := strings.TrimSpace(input.AgentID)
	host := strings.TrimSpace(input.Host)
	if agentID == "" || host == "" {
		return Claimed{Reason: ReasonAgentUnknown}, nil
	}
	if !m.holds() {
		return Claimed{Reason: ReasonEpochNotHeld}, nil
	}
	if _, err := m.SweepExpired(ctx); err != nil {
		return Claimed{}, err
	}

	outcome, err := m.claim(ctx, claimRequest{
		holder:  agentID,
		host:    host,
		query:   m.selectClaimable,
		args:    []any{m.retryMax, observeFirstBudget, host},
		derive:  agentEffect,
		subject: agentID,
	})
	if err != nil {
		return Claimed{}, err
	}

	claimed := Claimed{Reason: outcome.reason}
	if !outcome.hasWork {
		return claimed, nil
	}
	claimed = Claimed{
		HasWork:         true,
		AttemptID:       outcome.attemptID,
		IntentID:        outcome.intent.intentID,
		TargetRef:       outcome.intent.targetRef,
		Probe:           outcome.intent.probe,
		EffectClass:     outcome.intent.effectClass,
		Effect:          outcome.effect,
		Fence:           outcome.fence,
		LeaseExpiresAt:  outcome.leaseExpiresAt,
		CancelRequested: outcome.intent.cancelRequested.Valid,
	}
	return claimed, nil
}

func (m *Manager) ClaimManaged(ctx context.Context, input ManagedClaimInput) (ManagedClaimed, error) {
	holder := strings.TrimSpace(input.Holder)
	host := strings.TrimSpace(input.Host)
	operationID := strings.TrimSpace(input.OperationID)
	if holder == "" || host == "" || operationID == "" {
		return ManagedClaimed{Reason: ReasonUnknownAttempt}, nil
	}
	if !m.holds() {
		return ManagedClaimed{Reason: ReasonEpochNotHeld}, nil
	}
	if _, err := m.SweepExpired(ctx); err != nil {
		return ManagedClaimed{}, err
	}

	outcome, err := m.claim(ctx, claimRequest{
		holder:  holder,
		host:    host,
		query:   m.selectManaged,
		args:    []any{m.retryMax, observeFirstBudget, host, operationID},
		derive:  managedEffect,
		subject: holder,
	})
	if err != nil {
		return ManagedClaimed{}, err
	}
	if !outcome.hasWork {
		return ManagedClaimed{Reason: outcome.reason}, nil
	}

	intent := outcome.intent
	return ManagedClaimed{
		HasWork:         true,
		AttemptID:       outcome.attemptID,
		IntentID:        intent.intentID,
		OperationID:     intent.operationID,
		Step:            intent.stepName,
		TargetRef:       intent.targetRef,
		Service:         intent.service,
		Host:            intent.host,
		Instance:        instanceOf(intent.targetRef),
		Probe:           intent.probe,
		DesiredState:    intent.desiredState,
		EffectClass:     intent.effectClass,
		Fence:           outcome.fence,
		LeaseExpiresAt:  outcome.leaseExpiresAt,
		CancelRequested: intent.cancelRequested.Valid,
	}, nil
}

func agentEffect(m *Manager, intent intentRow) (effect.TypedEffect, bool) {
	if intent.probe == effect.ProbeCommandCompleted {
		command := commandOf(intent)
		if len(command) == 0 {
			return effect.TypedEffect{}, false
		}
		return effect.TypedEffect{Kind: effect.KindRunCommand, Argv: command, Stdin: []byte(intent.stdin.String)}, true
	}
	return m.derivation.Effect(intent.probe, intent.desiredState, intent.service, instanceOf(intent.targetRef), intent.probeOnly)
}

func commandOf(intent intentRow) []string {
	command := make([]string, 0, 4)
	if !intent.command.Valid || intent.command.String == "" {
		return command
	}
	if err := json.Unmarshal([]byte(intent.command.String), &command); err != nil {
		return []string{}
	}
	return command
}

func managedEffect(_ *Manager, _ intentRow) (effect.TypedEffect, bool) {
	return effect.TypedEffect{}, true
}

func (m *Manager) claim(ctx context.Context, request claimRequest) (claimOutcome, error) {
	var outcome claimOutcome
	err := m.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		intent, found, err := m.readClaimable(ctx, tx, request.query, request.args)
		if err != nil || !found {
			return err
		}
		derived, ok := request.derive(m, intent)
		if !ok {
			return nil
		}

		affected, err := m.applyClaim(ctx, tx, intent.intentID, request.holder)
		if err != nil || affected == 0 {
			return err
		}

		fence, leaseExpires, err := m.readClaim(ctx, tx, intent.intentID)
		if err != nil {
			return err
		}
		if fence <= intent.fence {
			return nil
		}

		attemptID, err := newID("attempt")
		if err != nil {
			return err
		}
		if err := m.insertAttempt(ctx, tx, attemptID, intent, fence, derived); err != nil {
			return err
		}
		if err := m.markExecuting(ctx, tx, intent.intentID, attemptID, request.holder, fence); err != nil {
			return err
		}
		if err := m.supersedeEarlier(ctx, tx, intent.intentID, fence); err != nil {
			return err
		}
		if err := m.markRunning(ctx, tx, intent.operationID, intent.stepID); err != nil {
			return err
		}
		retrying := intent.state == IntentUnresolved
		if retrying {
			if err := m.retryAudit(ctx, tx, intent, attemptID, fence, derived); err != nil {
				return err
			}
		}
		if err := audit.Append(ctx, tx, m.engine, audit.Event{
			Actor:           request.holder,
			Effective:       request.holder,
			Scope:           intent.scope,
			Action:          actionAttemptIssue,
			ObjectType:      objectAttempt,
			ObjectID:        attemptID,
			NewState:        AttemptIssued,
			ControllerEpoch: m.epochValue(),
			Detail: map[string]any{
				"intent_id":     intent.intentID,
				"operation_id":  intent.operationID,
				"fence":         fence,
				"effect":        effect.KindName(derived.Kind),
				"unit":          derived.Unit,
				"target":        derived.Target,
				"probe":         intent.probe,
				"effect_class":  intent.effectClass,
				"lease_seconds": int64(m.lease / time.Second),
			},
			CorrelationID: request.subject,
		}); err != nil {
			return err
		}

		outcome = claimOutcome{
			hasWork:        true,
			intent:         intent,
			attemptID:      attemptID,
			effect:         derived,
			fence:          fence,
			leaseExpiresAt: leaseExpires,
		}
		return nil
	})
	if err != nil {
		return claimOutcome{}, err
	}
	return outcome, nil
}

func (m *Manager) readClaimable(ctx context.Context, tx *sql.Tx, query string, args []any) (intentRow, bool, error) {
	var row intentRow
	err := tx.QueryRowContext(ctx, query, args...).Scan(
		&row.intentID, &row.stepID, &row.operationID, &row.stepName, &row.scope, &row.operationState, &row.targetRef,
		&row.service, &row.host, &row.desiredState, &row.probe, &row.effectClass, &row.state, &row.fence,
		&row.retryCount, &row.cancelRequested, &row.command, &row.stdin, &row.probeOnly,
	)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return intentRow{}, false, nil
	case err != nil:
		return intentRow{}, false, fmt.Errorf("attempt: cannot read a claimable target intent: %w", err)
	}
	return row, true, nil
}

func (m *Manager) applyClaim(ctx context.Context, tx *sql.Tx, intentID, agentID string) (int64, error) {
	result, err := tx.ExecContext(ctx, m.claimIntent, agentID, intentID)
	if err != nil {
		return 0, fmt.Errorf("attempt: cannot claim the target intent: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("attempt: cannot read the claim outcome: %w", err)
	}
	return affected, nil
}

func (m *Manager) readClaim(ctx context.Context, tx *sql.Tx, intentID string) (int64, time.Time, error) {
	query := store.Bind(m.engine, "SELECT fence, lease_expires_at FROM target_intent WHERE intent_id = ?")
	var fence int64
	var leaseExpires sql.NullTime
	if err := tx.QueryRowContext(ctx, query, intentID).Scan(&fence, &leaseExpires); err != nil {
		return 0, time.Time{}, fmt.Errorf("attempt: cannot read the claimed target intent: %w", err)
	}
	if !leaseExpires.Valid {
		return 0, time.Time{}, fmt.Errorf("attempt: the claimed target intent carries no lease")
	}
	return fence, leaseExpires.Time.UTC(), nil
}

func (m *Manager) insertAttempt(ctx context.Context, tx *sql.Tx, attemptID string, intent intentRow, fence int64, derived effect.TypedEffect) error {
	query := store.Bind(m.engine, "INSERT INTO attempt (attempt_id, intent_id, fence, state, command_digest, issued_at) VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP(6))")
	if _, err := tx.ExecContext(ctx, query, attemptID, intent.intentID, fence, AttemptIssued, commandDigest(intent, fence, derived)); err != nil {
		return fmt.Errorf("attempt: cannot record the attempt: %w", err)
	}
	return nil
}

func (m *Manager) markExecuting(ctx context.Context, tx *sql.Tx, intentID, attemptID, agentID string, fence int64) error {
	query := store.Bind(m.engine, "UPDATE target_intent SET state = ?, last_attempt_id = ? WHERE intent_id = ? AND holder = ? AND fence = ?")
	result, err := tx.ExecContext(ctx, query, IntentExecuting, attemptID, intentID, agentID, fence)
	if err != nil {
		return fmt.Errorf("attempt: cannot move the target intent to executing: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("attempt: cannot read the intent update: %w", err)
	}
	if affected != 1 {
		return fmt.Errorf("attempt: the claimed target intent %s is no longer held", intentID)
	}
	return nil
}

func (m *Manager) supersedeEarlier(ctx context.Context, tx *sql.Tx, intentID string, fence int64) error {
	query := store.Bind(m.engine, "UPDATE attempt SET state = ? WHERE intent_id = ? AND fence < ? AND state IN ('issued', 'acked')")
	if _, err := tx.ExecContext(ctx, query, AttemptSuperseded, intentID, fence); err != nil {
		return fmt.Errorf("attempt: cannot supersede the earlier attempt: %w", err)
	}
	return nil
}

func (m *Manager) markRunning(ctx context.Context, tx *sql.Tx, operationID, stepID string) error {
	stepUpdate := store.Bind(m.engine, "UPDATE operation_step SET state = ? WHERE step_id = ?")
	if _, err := tx.ExecContext(ctx, stepUpdate, StateRunning, stepID); err != nil {
		return fmt.Errorf("attempt: cannot move the operation step to running: %w", err)
	}
	operationUpdate := store.Bind(m.engine, "UPDATE operation SET state = ?, terminal_at = NULL WHERE operation_id = ? AND state IN ('approved', 'running', 'unresolved')")
	if _, err := tx.ExecContext(ctx, operationUpdate, StateRunning, operationID); err != nil {
		return fmt.Errorf("attempt: cannot move the operation to running: %w", err)
	}
	return nil
}

func (m *Manager) retryAudit(ctx context.Context, tx *sql.Tx, intent intentRow, attemptID string, fence int64, derived effect.TypedEffect) error {
	return audit.Append(ctx, tx, m.engine, audit.Event{
		Actor:           auditActor,
		Effective:       auditActor,
		Scope:           intent.scope,
		Action:          actionRetryScheduled,
		ObjectType:      objectAttempt,
		ObjectID:        attemptID,
		PrevState:       IntentUnresolved,
		NewState:        AttemptIssued,
		ControllerEpoch: m.epochValue(),
		Detail: map[string]any{
			"intent_id":     intent.intentID,
			"operation_id":  intent.operationID,
			"attempt_id":    attemptID,
			"fence":         fence,
			"effect_class":  intent.effectClass,
			"retry_count":   intent.retryCount + 1,
			"effect":        effect.KindName(derived.Kind),
			"probe_only":    intent.probeOnly,
			"max_automatic": m.retryMax,
		},
	})
}

func (m *Manager) holds() bool {
	return m.epoch != nil && m.epoch.Holds()
}

func (m *Manager) epochValue() int64 {
	if m.epoch == nil {
		return 0
	}
	return m.epoch.Value()
}

func (m *Manager) leaseExpression() string {
	seconds := int64(m.lease / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	if m.engine == store.EnginePostgres {
		return fmt.Sprintf("CURRENT_TIMESTAMP(6) + INTERVAL '%d seconds'", seconds)
	}
	return fmt.Sprintf("DATE_ADD(CURRENT_TIMESTAMP(6), INTERVAL %d SECOND)", seconds)
}

func instanceOf(targetRef string) string {
	parts := strings.Split(targetRef, "/")
	if len(parts) != 3 {
		return targetRef
	}
	return parts[2]
}

func commandDigest(intent intentRow, fence int64, derived effect.TypedEffect) string {
	encoded, err := json.Marshal(map[string]any{
		"intent_id":     intent.intentID,
		"fence":         fence,
		"effect":        effect.KindName(derived.Kind),
		"unit":          derived.Unit,
		"target":        derived.Target,
		"command":       derived.Argv,
		"stdin":         string(derived.Stdin),
		"probe":         intent.probe,
		"desired_state": intent.desiredState,
	})
	if err != nil {
		return ""
	}
	return digestOf(encoded)
}

func digestOf(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func newID(prefix string) (string, error) {
	buffer := make([]byte, idBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("attempt: cannot draw an identifier: %w", err)
	}
	return prefix + "_" + hex.EncodeToString(buffer), nil
}
