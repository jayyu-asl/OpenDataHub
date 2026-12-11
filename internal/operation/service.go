package operation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	StateApproved   = "approved"
	StateRunning    = "running"
	StateCancelling = "cancelling"
	StateCompleted  = "completed"
	StateFailed     = "failed"
	StateUnresolved = "unresolved"
	StateCancelled  = "cancelled"

	StateNotRun    = "not_run"
	StateClaimed   = "claimed"
	StateExecuting = "executing"

	actionSubmit    = "operation_submit"
	actionRefused   = "intent_refused"
	objectOperation = "operation"
	objectIntent    = "target_intent"

	defaultHistoryLimit = 50
	maxHistoryLimit     = 200

	idBytes = 16
)

var (
	ErrNoDatabase          = errors.New("operation: the management database is not open")
	ErrNotFound            = errors.New("operation: the operation is not found")
	ErrIdempotencyMismatch = errors.New("operation: the idempotency key is recorded with a different request")
	ErrUnattributable      = errors.New("operation: the submission carries no principal")
	ErrOperationTerminal   = errors.New("operation: the operation already reached a terminal state")
	ErrIntentNotOpen       = errors.New("operation: the target intent is not open for a decision")
	ErrDecisionUnknown     = errors.New("operation: the decision is not one of retry, accept_failed, accept_cancelled")
	ErrAttemptsMissing     = errors.New("operation: the attempt engine is not wired")
)

var operationStates = []string{
	StateApproved,
	StateRunning,
	StateCancelling,
	StateCompleted,
	StateFailed,
	StateUnresolved,
	StateCancelled,
}

var intentStates = []string{
	StateNotRun,
	StateClaimed,
	StateExecuting,
	StateCompleted,
	StateFailed,
	StateUnresolved,
	StateCancelling,
	StateCancelled,
}

type EpochAuthority interface {
	Value() int64
}

type CoverageGate interface {
	Refuse(ctx context.Context, scope string) error
}

type PrivilegeTarget struct {
	Ref       string
	Role      string
	Host      string
	Instance  string
	Preflight bool
}

type PrivilegeRefusal struct {
	Reason   string
	Role     string
	Instance string
	Account  string
	Entry    string
}

type PrivilegeGate interface {
	Refuse(ctx context.Context, scope string, targets []PrivilegeTarget) (map[string]PrivilegeRefusal, error)
}

type Options struct {
	DB         *store.DB
	Epoch      EpochAuthority
	Attempts   *attempt.Manager
	Coverage   CoverageGate
	Derivation privilege.Derivation
	Privileges PrivilegeGate
}

type Service struct {
	db         *store.DB
	engine     store.Engine
	epoch      EpochAuthority
	attempts   *attempt.Manager
	coverage   CoverageGate
	derivation privilege.Derivation
	privileges PrivilegeGate

	insertOperation   string
	selectOperation   string
	selectSteps       string
	selectIntents     string
	selectAttempts    string
	selectObservation string
}

type Submission struct {
	Scope          string
	IdempotencyKey string
	Kind           Kind
	Plan           Plan
	Actor          string
	Effective      string
	CorrelationID  string
}

type Result struct {
	Operation Operation
	Replayed  bool
}

type TargetIntent struct {
	ID                    string        `json:"intent_id"`
	Ref                   string        `json:"ref"`
	Service               string        `json:"service"`
	Host                  string        `json:"host"`
	DesiredState          string        `json:"desired_state"`
	Probe                 string        `json:"probe"`
	EffectClass           string        `json:"effect_class"`
	State                 string        `json:"state"`
	PreflightRefusal      string        `json:"preflight_refusal"`
	Fence                 int64         `json:"fence"`
	AttemptCount          int           `json:"attempt_count"`
	RetryCount            int           `json:"retry_count"`
	RefusalKind           string        `json:"refusal_kind"`
	RefusalOperation      string        `json:"refusal_operation"`
	RefusalCommand        string        `json:"refusal_command"`
	RefusalMissingList    string        `json:"refusal_missing_list"`
	CancelRequestedAt     *time.Time    `json:"cancel_requested_at" jsonschema:"nullable"`
	DecidingObservationID string        `json:"deciding_observation_id"`
	Attempts              []Attempt     `json:"attempts"`
	Observations          []Observation `json:"observations"`
}

type Observation struct {
	ID               string    `json:"observation_id"`
	AttemptID        string    `json:"attempt_id"`
	Probe            string    `json:"probe"`
	ObservedState    string    `json:"observed_state"`
	ExitStatus       int32     `json:"exit_status"`
	Stdout           string    `json:"stdout"`
	Stderr           string    `json:"stderr"`
	StdoutTruncated  bool      `json:"stdout_truncated"`
	StderrTruncated  bool      `json:"stderr_truncated"`
	SatisfiesSuccess bool      `json:"satisfies_success"`
	Terminal         bool      `json:"terminal"`
	ObservedAt       time.Time `json:"observed_at"`
}

type Attempt struct {
	ID                 string     `json:"attempt_id"`
	Fence              int64      `json:"fence"`
	State              string     `json:"state"`
	RefusalKind        string     `json:"refusal_kind"`
	RefusalOperation   string     `json:"refusal_operation"`
	RefusalCommand     string     `json:"refusal_command"`
	RefusalMissingList string     `json:"refusal_missing_list"`
	IssuedAt           time.Time  `json:"issued_at"`
	AckedAt            *time.Time `json:"acked_at" jsonschema:"nullable"`
	ResultAt           *time.Time `json:"result_at" jsonschema:"nullable"`
}

type StepState struct {
	ID        string         `json:"step_id"`
	Ordinal   int            `json:"ordinal"`
	Name      string         `json:"name"`
	State     string         `json:"state"`
	DependsOn []string       `json:"depends_on"`
	Intents   []TargetIntent `json:"intents"`
}

type Counts map[string]int

type StepProgress struct {
	StepID string `json:"step_id"`
	Name   string `json:"name"`
	Total  int    `json:"total"`
	Counts Counts `json:"counts"`
}

type Progress struct {
	Total  int            `json:"total"`
	Counts Counts         `json:"counts"`
	Steps  []StepProgress `json:"steps"`
}

type Operation struct {
	ID              string      `json:"operation_id"`
	Scope           string      `json:"scope"`
	Kind            Kind        `json:"kind"`
	State           string      `json:"state"`
	PlanDigest      string      `json:"plan_digest"`
	RequestDigest   string      `json:"request_digest"`
	Plan            Plan        `json:"plan"`
	RequestedBy     string      `json:"requested_by"`
	ApprovedBy      string      `json:"approved_by"`
	ApprovedAt      *time.Time  `json:"approved_at" jsonschema:"nullable"`
	CreatedAt       time.Time   `json:"created_at"`
	ControllerEpoch int64       `json:"controller_epoch"`
	Steps           []StepState `json:"steps"`
	Progress        Progress    `json:"progress"`
}

type Summary struct {
	ID              string     `json:"operation_id"`
	Scope           string     `json:"scope"`
	Kind            Kind       `json:"kind"`
	State           string     `json:"state"`
	PlanDigest      string     `json:"plan_digest"`
	RequestedBy     string     `json:"requested_by"`
	ApprovedBy      string     `json:"approved_by"`
	ApprovedAt      *time.Time `json:"approved_at" jsonschema:"nullable"`
	CreatedAt       time.Time  `json:"created_at"`
	ControllerEpoch int64      `json:"controller_epoch"`
}

type HistoryFilter struct {
	Scope   string
	Service string
	Host    string
	State   string
	Limit   int
}

type CancelInput struct {
	Scope         string
	OperationID   string
	Actor         string
	Effective     string
	CorrelationID string
}

type DecisionInput struct {
	Scope         string
	OperationID   string
	IntentID      string
	Decision      string
	Actor         string
	Effective     string
	CorrelationID string
}

type preparedStep struct {
	id        string
	ordinal   int
	name      string
	dependsOn string
	intents   []preparedIntent
}

type preparedIntent struct {
	id           string
	ref          string
	service      string
	host         string
	desiredState string
	probe        string
	effectClass  string
	command      []string
	stdin        sql.NullString
}

type prepared struct {
	scope         string
	key           string
	kind          Kind
	actor         string
	effective     string
	correlationID string
	snapshot      []byte
	planDigest    string
	requestDigest string
	operationID   string
	steps         []preparedStep
	targets       int
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}

	engine := opts.DB.Engine()
	service := &Service{db: opts.DB, engine: engine, epoch: opts.Epoch, attempts: opts.Attempts, coverage: opts.Coverage, derivation: opts.Derivation, privileges: opts.Privileges}

	insert := "INSERT INTO operation (operation_id, idempotency_key, kind, scope, plan_digest, plan_snapshot, request_digest, state, requested_by, approved_by, approved_at, controller_epoch, created_at) " +
		"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP(6), ?, CURRENT_TIMESTAMP(6))"
	if engine == store.EnginePostgres {
		insert += " ON CONFLICT (idempotency_key) DO NOTHING"
	}
	service.insertOperation = store.Bind(engine, insert)
	service.selectOperation = store.Bind(engine, "SELECT operation_id, scope, kind, state, plan_digest, request_digest, plan_snapshot, requested_by, approved_by, approved_at, created_at, controller_epoch FROM operation WHERE operation_id = ? AND scope = ?")
	service.selectSteps = store.Bind(engine, "SELECT step_id, ordinal, name, state, depends_on FROM operation_step WHERE operation_id = ? ORDER BY ordinal")
	service.selectIntents = store.Bind(engine, "SELECT t.intent_id, t.step_id, t.target_ref, t.service, t.host, t.desired_state, t.success_probe, t.effect_class, t.state, t.preflight_refusal, t.fence, t.attempt_count, t.retry_count, t.cancel_requested_at, t.terminal_observation_id FROM target_intent t JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ? ORDER BY s.ordinal, t.target_ref")
	service.selectAttempts = store.Bind(engine, "SELECT a.attempt_id, a.intent_id, a.fence, a.state, a.refusal_kind, a.refusal_operation, a.refusal_command, a.refusal_missing_list, a.issued_at, a.acked_at, a.result_at FROM attempt a JOIN target_intent t ON t.intent_id = a.intent_id JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ? ORDER BY a.fence")
	service.selectObservation = store.Bind(engine, "SELECT o.observation_id, o.intent_id, o.attempt_id, o.probe, o.observed_state, o.exit_status, o.stdout, o.stderr, o.stdout_truncated, o.stderr_truncated, o.satisfies_success, o.terminal, o.observed_at FROM observation o JOIN target_intent t ON t.intent_id = o.intent_id JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ? ORDER BY o.observed_at, o.observation_id")
	return service, nil
}

func (s *Service) Submit(ctx context.Context, submission Submission) (Result, error) {
	if s.coverage != nil {
		if err := s.coverage.Refuse(ctx, submission.Scope); err != nil {
			return Result{}, err
		}
	}

	record, err := prepare(submission)
	if err != nil {
		return Result{}, err
	}

	dispatched := !attempt.ManagedKind(string(submission.Kind)) && submission.Kind != KindAgentCommand
	if dispatched {
		if err := s.refuseUndeclaredTargets(submission.Plan); err != nil {
			return Result{}, err
		}
	}

	refusals := map[string]PrivilegeRefusal{}
	if dispatched && s.privileges != nil {
		refusals, err = s.privileges.Refuse(ctx, submission.Scope, privilegeTargets(submission.Plan))
		if err != nil {
			return Result{}, err
		}
	}

	operationID := ""
	replayed := false
	err = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		id, existing, err := s.insert(ctx, tx, record, refusals)
		if err != nil {
			return err
		}
		operationID, replayed = id, existing
		return nil
	})
	if err != nil {
		return Result{}, err
	}

	recorded, err := s.Get(ctx, record.scope, operationID)
	if err != nil {
		return Result{}, err
	}
	return Result{Operation: recorded, Replayed: replayed}, nil
}

func (s *Service) refuseUndeclaredTargets(plan Plan) error {
	for _, step := range plan.Steps {
		for _, target := range step.Targets {
			service, _, instance, err := splitRef(target.Ref)
			if err != nil {
				continue
			}
			if _, declared := s.derivation.Effect(target.Probe, target.DesiredState, service, instance, false); declared {
				continue
			}
			return api.Deny(api.CodeConflict, map[string]string{
				"reason":   ReasonUnitNotDeclared,
				"service":  service,
				"instance": instance,
				"probe":    target.Probe,
			})
		}
	}
	return nil
}

func (s *Service) Get(ctx context.Context, scope string, operationID string) (Operation, error) {
	if strings.TrimSpace(scope) == "" || strings.TrimSpace(operationID) == "" {
		return Operation{}, ErrNotFound
	}

	var record Operation
	var kind, snapshot string
	var approvedBy sql.NullString
	var approvedAt sql.NullTime
	err := s.db.SQL().QueryRowContext(ctx, s.selectOperation, operationID, scope).Scan(
		&record.ID, &record.Scope, &kind, &record.State, &record.PlanDigest, &record.RequestDigest,
		&snapshot, &record.RequestedBy, &approvedBy, &approvedAt, &record.CreatedAt, &record.ControllerEpoch,
	)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Operation{}, ErrNotFound
	case err != nil:
		return Operation{}, fmt.Errorf("operation: cannot read the operation: %w", err)
	}

	record.Kind = Kind(kind)
	record.CreatedAt = record.CreatedAt.UTC()
	if approvedBy.Valid {
		record.ApprovedBy = approvedBy.String
	}
	if approvedAt.Valid {
		moment := approvedAt.Time.UTC()
		record.ApprovedAt = &moment
	}
	if err := json.Unmarshal([]byte(snapshot), &record.Plan); err != nil {
		return Operation{}, fmt.Errorf("operation: cannot decode the recorded plan: %w", err)
	}

	steps, err := s.readSteps(ctx, operationID)
	if err != nil {
		return Operation{}, err
	}
	record.Steps = steps
	record.Progress = DeriveProgress(steps)
	return record, nil
}

func (s *Service) Cancel(ctx context.Context, input CancelInput) (Operation, error) {
	if s.attempts == nil {
		return Operation{}, ErrAttemptsMissing
	}
	err := s.attempts.Cancel(ctx, attempt.CancelInput{
		Scope:         input.Scope,
		OperationID:   input.OperationID,
		Actor:         input.Actor,
		Effective:     input.Effective,
		CorrelationID: input.CorrelationID,
	})
	if err != nil {
		return Operation{}, mapAttemptError(err)
	}
	return s.Get(ctx, input.Scope, input.OperationID)
}

func (s *Service) Decide(ctx context.Context, input DecisionInput) (Operation, error) {
	if s.attempts == nil {
		return Operation{}, ErrAttemptsMissing
	}
	if !decisionKnown(input.Decision) {
		return Operation{}, ErrDecisionUnknown
	}
	_, err := s.attempts.Decide(ctx, attempt.OperatorDecisionInput{
		Scope:         input.Scope,
		OperationID:   input.OperationID,
		IntentID:      input.IntentID,
		Decision:      input.Decision,
		Actor:         input.Actor,
		Effective:     input.Effective,
		CorrelationID: input.CorrelationID,
	})
	if err != nil {
		return Operation{}, mapAttemptError(err)
	}
	return s.Get(ctx, input.Scope, input.OperationID)
}

func mapAttemptError(err error) error {
	switch {
	case errors.Is(err, attempt.ErrOperationNotFound), errors.Is(err, attempt.ErrIntentNotFound):
		return ErrNotFound
	case errors.Is(err, attempt.ErrOperationTerminal):
		return ErrOperationTerminal
	case errors.Is(err, attempt.ErrIntentNotOpen):
		return ErrIntentNotOpen
	case errors.Is(err, attempt.ErrDecisionUnknown):
		return ErrDecisionUnknown
	}
	return err
}

func decisionKnown(decision string) bool {
	switch decision {
	case attempt.DecisionRetry, attempt.DecisionAcceptFailed, attempt.DecisionAcceptCancelled:
		return true
	}
	return false
}

func (s *Service) History(ctx context.Context, filter HistoryFilter) ([]Summary, error) {
	if strings.TrimSpace(filter.Scope) == "" {
		return nil, &FieldError{Field: "scope", Reason: ReasonRequired}
	}
	if filter.State != "" && !contains(operationStates, filter.State) {
		return nil, &FieldError{Field: "state", Reason: ReasonUnknown}
	}

	limit := filter.Limit
	if limit == 0 {
		limit = defaultHistoryLimit
	}
	if limit < 1 || limit > maxHistoryLimit {
		return nil, &FieldError{Field: "limit", Reason: ReasonMalformed}
	}

	query := "SELECT o.operation_id, o.scope, o.kind, o.state, o.plan_digest, o.requested_by, o.approved_by, o.approved_at, o.created_at, o.controller_epoch FROM operation o WHERE o.scope = ?"
	arguments := []any{filter.Scope}
	if filter.State != "" {
		query += " AND o.state = ?"
		arguments = append(arguments, filter.State)
	}
	if filter.Service != "" {
		query += " AND EXISTS (SELECT 1 FROM operation_step s JOIN target_intent t ON t.step_id = s.step_id WHERE s.operation_id = o.operation_id AND t.service = ?)"
		arguments = append(arguments, filter.Service)
	}
	if filter.Host != "" {
		query += " AND EXISTS (SELECT 1 FROM operation_step s JOIN target_intent t ON t.step_id = s.step_id WHERE s.operation_id = o.operation_id AND t.host = ?)"
		arguments = append(arguments, filter.Host)
	}
	query += " ORDER BY o.created_at DESC, o.operation_id DESC LIMIT ?"
	arguments = append(arguments, limit)

	rows, err := s.db.SQL().QueryContext(ctx, store.Bind(s.engine, query), arguments...)
	if err != nil {
		return nil, fmt.Errorf("operation: cannot read the operation history: %w", err)
	}
	defer func() { _ = rows.Close() }()

	summaries := make([]Summary, 0, limit)
	for rows.Next() {
		var summary Summary
		var kind string
		var approvedBy sql.NullString
		var approvedAt sql.NullTime
		if err := rows.Scan(&summary.ID, &summary.Scope, &kind, &summary.State, &summary.PlanDigest,
			&summary.RequestedBy, &approvedBy, &approvedAt, &summary.CreatedAt, &summary.ControllerEpoch); err != nil {
			return nil, fmt.Errorf("operation: cannot read an operation summary: %w", err)
		}
		summary.Kind = Kind(kind)
		summary.CreatedAt = summary.CreatedAt.UTC()
		if approvedBy.Valid {
			summary.ApprovedBy = approvedBy.String
		}
		if approvedAt.Valid {
			moment := approvedAt.Time.UTC()
			summary.ApprovedAt = &moment
		}
		summaries = append(summaries, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("operation: cannot read the operation history: %w", err)
	}
	return summaries, nil
}

func DeriveProgress(steps []StepState) Progress {
	progress := Progress{Counts: emptyCounts(), Steps: make([]StepProgress, 0, len(steps))}
	for _, step := range steps {
		counts := emptyCounts()
		for _, intent := range step.Intents {
			counts[intent.State]++
			progress.Counts[intent.State]++
			progress.Total++
		}
		progress.Steps = append(progress.Steps, StepProgress{
			StepID: step.ID,
			Name:   step.Name,
			Total:  len(step.Intents),
			Counts: counts,
		})
	}
	return progress
}

func emptyCounts() Counts {
	counts := make(Counts, len(intentStates))
	for _, state := range intentStates {
		counts[state] = 0
	}
	return counts
}

func prepare(submission Submission) (prepared, error) {
	scope := strings.TrimSpace(submission.Scope)
	if scope == "" {
		return prepared{}, &FieldError{Field: "scope", Reason: ReasonRequired}
	}

	key := strings.TrimSpace(submission.IdempotencyKey)
	if key == "" {
		return prepared{}, &FieldError{Field: "idempotency_key", Reason: ReasonRequired}
	}
	if len(key) > maxKeyLength {
		return prepared{}, &FieldError{Field: "idempotency_key", Reason: ReasonTooLong}
	}
	if strings.TrimSpace(string(submission.Kind)) == "" {
		return prepared{}, &FieldError{Field: "kind", Reason: ReasonRequired}
	}
	if !validKind(submission.Kind) {
		return prepared{}, &FieldError{Field: "kind", Reason: ReasonMalformed}
	}
	if err := submission.Plan.Validate(); err != nil {
		return prepared{}, err
	}

	actor := strings.TrimSpace(submission.Actor)
	if actor == "" {
		return prepared{}, ErrUnattributable
	}
	effective := strings.TrimSpace(submission.Effective)
	if effective == "" {
		effective = actor
	}

	snapshot, err := submission.Plan.Canonical()
	if err != nil {
		return prepared{}, err
	}
	planDigest := digestOf(snapshot)

	record := prepared{
		scope:         scope,
		key:           key,
		kind:          submission.Kind,
		actor:         actor,
		effective:     effective,
		correlationID: submission.CorrelationID,
		snapshot:      snapshot,
		planDigest:    planDigest,
		requestDigest: requestDigest(scope, submission.Kind, actor, planDigest),
		targets:       submission.Plan.TargetCount(),
	}

	record.operationID, err = newID("op")
	if err != nil {
		return prepared{}, err
	}

	record.steps = make([]preparedStep, 0, len(submission.Plan.Steps))
	for ordinal, step := range submission.Plan.Steps {
		stepID, err := newID("step")
		if err != nil {
			return prepared{}, err
		}
		dependsOn, err := json.Marshal(dependenciesOf(step))
		if err != nil {
			return prepared{}, fmt.Errorf("operation: cannot encode the step dependencies: %w", err)
		}

		preparedStep := preparedStep{
			id:        stepID,
			ordinal:   ordinal + 1,
			name:      step.Name,
			dependsOn: string(dependsOn),
			intents:   make([]preparedIntent, 0, len(step.Targets)),
		}
		for _, target := range step.Targets {
			intentID, err := newID("intent")
			if err != nil {
				return prepared{}, err
			}
			service, host, _, _ := splitRef(target.Ref)
			preparedStep.intents = append(preparedStep.intents, preparedIntent{
				id:           intentID,
				ref:          target.Ref,
				service:      service,
				host:         host,
				desiredState: target.DesiredState,
				probe:        target.Probe,
				effectClass:  target.EffectClass,
				command:      target.Command,
				stdin:        stdinOf(target.Stdin),
			})
		}
		record.steps = append(record.steps, preparedStep)
	}
	return record, nil
}

func commandOf(intent preparedIntent) string {
	if len(intent.command) == 0 {
		return "[]"
	}
	encoded, err := json.Marshal(intent.command)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

func stdinOf(stdin string) sql.NullString {
	if stdin == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: stdin, Valid: true}
}

func dependenciesOf(step Step) []string {
	if len(step.DependsOn) == 0 {
		return []string{}
	}
	return append(make([]string, 0, len(step.DependsOn)), step.DependsOn...)
}

func (s *Service) insert(ctx context.Context, tx *sql.Tx, record prepared, refusals map[string]PrivilegeRefusal) (string, bool, error) {
	result, err := tx.ExecContext(ctx, s.insertOperation,
		record.operationID, record.key, string(record.kind), record.scope, record.planDigest, string(record.snapshot),
		record.requestDigest, StateApproved, record.actor, record.actor, s.controllerEpoch(),
	)
	if s.engine == store.EngineMySQL && store.IsDuplicateKey(err) {
		return s.resolve(ctx, tx, record)
	}
	if err != nil {
		return "", false, fmt.Errorf("operation: cannot record the operation: %w", err)
	}
	if s.engine == store.EnginePostgres {
		inserted, err := result.RowsAffected()
		if err != nil {
			return "", false, fmt.Errorf("operation: cannot read the operation insert: %w", err)
		}
		if inserted == 0 {
			return s.resolve(ctx, tx, record)
		}
	}

	insertStep := store.Bind(s.engine, "INSERT INTO operation_step (step_id, operation_id, ordinal, name, state, depends_on) VALUES (?, ?, ?, ?, ?, ?)")
	insertIntent := store.Bind(s.engine, "INSERT INTO target_intent (intent_id, step_id, target_ref, service, host, desired_state, success_probe, effect_class, state, preflight_refusal, fence, attempt_count, command, stdin) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)")
	for _, step := range record.steps {
		if _, err := tx.ExecContext(ctx, insertStep, step.id, record.operationID, step.ordinal, step.name, StateApproved, step.dependsOn); err != nil {
			return "", false, fmt.Errorf("operation: cannot record the operation step: %w", err)
		}
		for _, intent := range step.intents {
			state, reason := StateNotRun, ""
			if refusal, refused := refusals[intent.ref]; refused {
				state, reason = StateFailed, refusal.Reason
			}
			if _, err := tx.ExecContext(ctx, insertIntent, intent.id, step.id, intent.ref, intent.service, intent.host, intent.desiredState, intent.probe, intent.effectClass, state, reason, commandOf(intent), intent.stdin); err != nil {
				return "", false, fmt.Errorf("operation: cannot record the target intent: %w", err)
			}
			if reason == "" {
				continue
			}
			if err := audit.Append(ctx, tx, s.engine, s.refusalEvent(record, intent, refusals[intent.ref])); err != nil {
				return "", false, err
			}
		}
	}

	if err := audit.Append(ctx, tx, s.engine, s.submitEvent(record)); err != nil {
		return "", false, err
	}
	return record.operationID, false, nil
}

func (s *Service) resolve(ctx context.Context, tx *sql.Tx, record prepared) (string, bool, error) {
	query := store.Bind(s.engine, "SELECT operation_id, request_digest FROM operation WHERE idempotency_key = ?")
	var operationID, requestDigest string
	err := tx.QueryRowContext(ctx, query, record.key).Scan(&operationID, &requestDigest)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, fmt.Errorf("operation: the idempotency key %q is not readable after a duplicate", record.key)
	case err != nil:
		return "", false, fmt.Errorf("operation: cannot read the operation by its idempotency key: %w", err)
	}
	if requestDigest != record.requestDigest {
		return "", false, ErrIdempotencyMismatch
	}
	return operationID, true, nil
}

func (s *Service) submitEvent(record prepared) audit.Event {
	return audit.Event{
		Actor:           record.actor,
		Effective:       record.effective,
		Scope:           record.scope,
		Action:          actionSubmit,
		ObjectType:      objectOperation,
		ObjectID:        record.operationID,
		NewState:        StateApproved,
		ControllerEpoch: s.controllerEpoch(),
		Detail: map[string]any{
			"kind":                 string(record.kind),
			"plan_digest":          record.planDigest,
			"request_digest":       record.requestDigest,
			"step_count":           len(record.steps),
			"target_count":         record.targets,
			"cross_cluster_impact": record.scope == api.ManagerScope,
		},
		CorrelationID: record.correlationID,
	}
}

func privilegeTargets(plan Plan) []PrivilegeTarget {
	targets := make([]PrivilegeTarget, 0, plan.TargetCount())
	for _, step := range plan.Steps {
		for _, target := range step.Targets {
			service, host, instance, err := splitRef(target.Ref)
			if err != nil {
				continue
			}
			targets = append(targets, PrivilegeTarget{
				Ref:       target.Ref,
				Role:      service,
				Host:      host,
				Instance:  instance,
				Preflight: target.Probe == ProbeEffectivePrivileges,
			})
		}
	}
	return targets
}

func (s *Service) refusalEvent(record prepared, intent preparedIntent, refusal PrivilegeRefusal) audit.Event {
	return audit.Event{
		Actor:           record.actor,
		Effective:       record.effective,
		Scope:           record.scope,
		Action:          actionRefused,
		ObjectType:      objectIntent,
		ObjectID:        intent.id,
		NewState:        StateFailed,
		ControllerEpoch: s.controllerEpoch(),
		Detail: map[string]any{
			"operation_id": record.operationID,
			"target_ref":   intent.ref,
			"host":         intent.host,
			"reason":       refusal.Reason,
			"role":         refusal.Role,
			"instance":     refusal.Instance,
			"account":      refusal.Account,
			"entry":        refusal.Entry,
		},
		CorrelationID: record.correlationID,
	}
}

func (s *Service) readSteps(ctx context.Context, operationID string) ([]StepState, error) {
	rows, err := s.db.SQL().QueryContext(ctx, s.selectSteps, operationID)
	if err != nil {
		return nil, fmt.Errorf("operation: cannot read the operation steps: %w", err)
	}
	defer func() { _ = rows.Close() }()

	steps := make([]StepState, 0, 4)
	byID := map[string]int{}
	for rows.Next() {
		var step StepState
		var dependsOn string
		if err := rows.Scan(&step.ID, &step.Ordinal, &step.Name, &step.State, &dependsOn); err != nil {
			return nil, fmt.Errorf("operation: cannot read an operation step: %w", err)
		}
		if err := json.Unmarshal([]byte(dependsOn), &step.DependsOn); err != nil {
			return nil, fmt.Errorf("operation: cannot decode the step dependencies: %w", err)
		}
		if step.DependsOn == nil {
			step.DependsOn = []string{}
		}
		step.Intents = []TargetIntent{}
		byID[step.ID] = len(steps)
		steps = append(steps, step)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("operation: cannot read the operation steps: %w", err)
	}

	intents, err := s.db.SQL().QueryContext(ctx, s.selectIntents, operationID)
	if err != nil {
		return nil, fmt.Errorf("operation: cannot read the target intents: %w", err)
	}
	defer func() { _ = intents.Close() }()

	for intents.Next() {
		var intent TargetIntent
		var stepID string
		var cancelRequestedAt sql.NullTime
		var terminalObservationID sql.NullString
		if err := intents.Scan(&intent.ID, &stepID, &intent.Ref, &intent.Service, &intent.Host,
			&intent.DesiredState, &intent.Probe, &intent.EffectClass, &intent.State, &intent.PreflightRefusal, &intent.Fence, &intent.AttemptCount,
			&intent.RetryCount, &cancelRequestedAt, &terminalObservationID); err != nil {
			return nil, fmt.Errorf("operation: cannot read a target intent: %w", err)
		}
		if cancelRequestedAt.Valid {
			moment := cancelRequestedAt.Time.UTC()
			intent.CancelRequestedAt = &moment
		}
		intent.DecidingObservationID = terminalObservationID.String
		index, found := byID[stepID]
		if !found {
			continue
		}
		intent.Attempts = []Attempt{}
		intent.Observations = []Observation{}
		steps[index].Intents = append(steps[index].Intents, intent)
	}
	if err := intents.Err(); err != nil {
		return nil, fmt.Errorf("operation: cannot read the target intents: %w", err)
	}

	if err := s.readAttempts(ctx, operationID, steps); err != nil {
		return nil, err
	}
	if err := s.readObservations(ctx, operationID, steps); err != nil {
		return nil, err
	}
	return steps, nil
}

func (s *Service) readAttempts(ctx context.Context, operationID string, steps []StepState) error {
	rows, err := s.db.SQL().QueryContext(ctx, s.selectAttempts, operationID)
	if err != nil {
		return fmt.Errorf("operation: cannot read the operation attempts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	positions := positionsOf(steps)

	for rows.Next() {
		var record Attempt
		var intentID string
		var ackedAt, resultAt sql.NullTime
		if err := rows.Scan(&record.ID, &intentID, &record.Fence, &record.State, &record.RefusalKind, &record.RefusalOperation, &record.RefusalCommand, &record.RefusalMissingList, &record.IssuedAt, &ackedAt, &resultAt); err != nil {
			return fmt.Errorf("operation: cannot read an operation attempt: %w", err)
		}
		record.IssuedAt = record.IssuedAt.UTC()
		if ackedAt.Valid {
			moment := ackedAt.Time.UTC()
			record.AckedAt = &moment
		}
		if resultAt.Valid {
			moment := resultAt.Time.UTC()
			record.ResultAt = &moment
		}
		position, found := positions[intentID]
		if !found {
			continue
		}
		intent := &steps[position[0]].Intents[position[1]]
		intent.Attempts = append(intent.Attempts, record)
		if record.RefusalKind != "" {
			intent.RefusalKind = record.RefusalKind
			intent.RefusalOperation = record.RefusalOperation
			intent.RefusalCommand = record.RefusalCommand
			intent.RefusalMissingList = record.RefusalMissingList
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("operation: cannot read the operation attempts: %w", err)
	}
	return nil
}

func (s *Service) readObservations(ctx context.Context, operationID string, steps []StepState) error {
	rows, err := s.db.SQL().QueryContext(ctx, s.selectObservation, operationID)
	if err != nil {
		return fmt.Errorf("operation: cannot read the operation observations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	positions := positionsOf(steps)

	for rows.Next() {
		var record Observation
		var intentID string
		var attemptID, stdout, stderr sql.NullString
		if err := rows.Scan(&record.ID, &intentID, &attemptID, &record.Probe, &record.ObservedState,
			&record.ExitStatus, &stdout, &stderr, &record.StdoutTruncated, &record.StderrTruncated,
			&record.SatisfiesSuccess, &record.Terminal, &record.ObservedAt); err != nil {
			return fmt.Errorf("operation: cannot read an operation observation: %w", err)
		}
		record.AttemptID = attemptID.String
		record.Stdout = stdout.String
		record.Stderr = stderr.String
		record.ObservedAt = record.ObservedAt.UTC()
		position, found := positions[intentID]
		if !found {
			continue
		}
		intent := &steps[position[0]].Intents[position[1]]
		intent.Observations = append(intent.Observations, record)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("operation: cannot read the operation observations: %w", err)
	}
	return nil
}

func positionsOf(steps []StepState) map[string][2]int {
	positions := map[string][2]int{}
	for stepIndex, step := range steps {
		for intentIndex, intent := range step.Intents {
			positions[intent.ID] = [2]int{stepIndex, intentIndex}
		}
	}
	return positions
}

func (s *Service) controllerEpoch() int64 {
	if s.epoch == nil {
		return 0
	}
	return s.epoch.Value()
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func newID(prefix string) (string, error) {
	buffer := make([]byte, idBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("operation: cannot draw an identifier: %w", err)
	}
	return prefix + "_" + hex.EncodeToString(buffer), nil
}
