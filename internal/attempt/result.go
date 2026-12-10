package attempt

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	maxProbeLength     = 128
	maxObservedLength  = 255
	maxPrivilegeLength = 255
	maxOperationLength = 64
	maxCommandLength   = 512
	maxAccountLength   = 255
)

var terminalIntents = map[string]struct{}{
	IntentCompleted: {},
	IntentFailed:    {},
	IntentCancelled: {},
}

func (m *Manager) Result(ctx context.Context, input ResultInput) (Decision, error) {
	agentID := strings.TrimSpace(input.AgentID)
	attemptID := strings.TrimSpace(input.AttemptID)
	if agentID == "" || attemptID == "" {
		return Decision{Reason: ReasonUnknownAttempt}, nil
	}
	if !m.holds() {
		return Decision{Reason: ReasonEpochNotHeld}, nil
	}

	var decision Decision
	err := m.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		watermark, err := m.recordWatermark(ctx, tx, agentID, input.EvictedThroughSeq)
		if err != nil {
			return err
		}

		intentID, attemptState, found, err := m.readAttempt(ctx, tx, attemptID, input.Fence)
		if err != nil {
			return err
		}
		if !found {
			if watermark > 0 {
				decision = Decision{Reason: ReasonEvidenceEvicted}
				return nil
			}
			decision = Decision{Reason: ReasonUnknownAttempt}
			return nil
		}

		intent, found, err := m.lockIntent(ctx, tx, intentID)
		if err != nil {
			return err
		}
		if !found {
			decision = Decision{Reason: ReasonUnknownAttempt}
			return nil
		}

		if intent.fence != input.Fence {
			if err := m.recordStale(ctx, tx, intent, attemptID, input); err != nil {
				return err
			}
			decision = Decision{Accepted: true, Reason: ReasonStaleFence}
			return nil
		}
		if !intent.holder.Valid || intent.holder.String != agentID {
			decision = Decision{Reason: ReasonAuthorityLost}
			return nil
		}
		if attemptState == AttemptResultReceived {
			decision = Decision{Accepted: true, Reason: ReasonAlreadyRecorded}
			return nil
		}
		if !effect.OutcomeKnown(input.Outcome) {
			decision = Decision{Reason: ReasonInvalidResult}
			return nil
		}
		if input.Outcome == effect.OutcomeFailed && !effect.RefusalKnown(input.RefusalKind) {
			decision = Decision{Reason: ReasonInvalidResult}
			return nil
		}
		if input.Outcome == effect.OutcomeObserved && input.RefusalKind != "" {
			decision = Decision{Reason: ReasonInvalidResult}
			return nil
		}
		if !refusalRecord(input) {
			decision = Decision{Reason: ReasonInvalidResult}
			return nil
		}
		if input.Source != "" && input.Source != SourceAgent && input.Source != SourceManager {
			decision = Decision{Reason: ReasonInvalidResult}
			return nil
		}
		if _, terminal := terminalIntents[intent.state]; terminal {
			decision = Decision{Accepted: true, Reason: intent.state}
			return nil
		}

		decision, err = m.record(ctx, tx, intent, attemptID, input)
		if err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return Decision{}, err
	}
	return decision, nil
}

func (m *Manager) recordWatermark(ctx context.Context, tx *sql.Tx, agentID string, watermark uint64) (uint64, error) {
	var stored int64
	err := tx.QueryRowContext(ctx, m.readWatermark, agentID).Scan(&stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		stored = 0
	case err != nil:
		return 0, fmt.Errorf("attempt: cannot read the agent buffer watermark: %w", err)
	}
	if int64(watermark) <= stored {
		return uint64(stored), nil
	}
	if _, err := tx.ExecContext(ctx, m.writeWatermark, agentID, int64(watermark)); err != nil {
		return 0, fmt.Errorf("attempt: cannot record the agent buffer watermark: %w", err)
	}
	return watermark, nil
}

func (m *Manager) record(ctx context.Context, tx *sql.Tx, intent intentRow, attemptID string, input ResultInput) (Decision, error) {
	reading := readingOf(input)
	if m.privileges != nil && reading.probe == effect.ProbeEffectivePrivileges && listingRead(reading.observed) {
		if err := m.privileges.Record(ctx, tx, EffectivePrivileges{
			Host:          intent.host,
			State:         reading.observed,
			Granted:       input.EffectivePrivileges,
			AgentID:       input.AgentID,
			Scope:         intent.scope,
			CorrelationID: input.CorrelationID,
		}); err != nil {
			return Decision{}, err
		}
	}

	hasObservation := reading.probe != "" && reading.observed != ""
	satisfies := reading.applied(intent)

	cancelling := intent.state == IntentCancelling
	stopObserved := cancelling && hasObservation && reading.probe == intent.probe && effect.ObservedNotApplied(intent.probe, intent.desiredState, reading.observed)

	observationID := ""
	if hasObservation {
		id, err := newID("observation")
		if err != nil {
			return Decision{}, err
		}
		reading.satisfies = satisfies
		if err := m.insertObservation(ctx, tx, id, intent.intentID, attemptID, reading, input); err != nil {
			return Decision{}, err
		}
		observationID = id
	}

	outputState := IntentUnresolved
	switch {
	case cancelling && stopObserved:
		outputState = IntentCancelled
	case cancelling:
		outputState = IntentCancelling
	case input.Outcome == effect.OutcomeFailed:
		outputState = IntentFailed
	case satisfies:
		outputState = IntentCompleted
	}

	terminal := ""
	if outputState == IntentCompleted || outputState == IntentCancelled {
		terminal = observationID
	}
	query := store.Bind(m.engine, "UPDATE target_intent SET state = ?, terminal_observation_id = ? WHERE intent_id = ? AND holder = ? AND fence = ? AND state IN ('claimed', 'executing', 'unresolved', 'cancelling')")
	result, err := tx.ExecContext(ctx, query, outputState, nullable(terminal), intent.intentID, input.AgentID, input.Fence)
	if err != nil {
		return Decision{}, fmt.Errorf("attempt: cannot record the intent outcome: %w", err)
	}
	applied, err := result.RowsAffected()
	if err != nil {
		return Decision{}, fmt.Errorf("attempt: cannot read the intent outcome: %w", err)
	}
	if applied != 1 {
		held, err := m.intentHeld(ctx, tx, intent.intentID, input.AgentID, input.Fence)
		if err != nil {
			return Decision{}, err
		}
		if !held {
			if err := m.insertStaleAudit(ctx, tx, intent, attemptID, input, "fence_moved"); err != nil {
				return Decision{}, err
			}
			return Decision{Accepted: true, Reason: ReasonStaleFence}, nil
		}
	}

	attemptUpdate := store.Bind(m.engine, "UPDATE attempt SET state = ?, refusal_kind = ?, refusal_operation = ?, refusal_command = ?, refusal_missing_list = ?, result_at = CURRENT_TIMESTAMP(6) WHERE attempt_id = ? AND fence = ? AND state IN ('issued', 'acked')")
	if _, err := tx.ExecContext(ctx, attemptUpdate, AttemptResultReceived, input.RefusalKind,
		bounded(input.Operation, maxOperationLength), bounded(input.Command, maxCommandLength), bounded(input.MissingList, maxAccountLength),
		attemptID, input.Fence); err != nil {
		return Decision{}, fmt.Errorf("attempt: cannot record the result: %w", err)
	}

	if terminal != "" {
		mark := store.Bind(m.engine, "UPDATE observation SET terminal = ? WHERE observation_id = ?")
		if _, err := tx.ExecContext(ctx, mark, true, observationID); err != nil {
			return Decision{}, fmt.Errorf("attempt: cannot mark the terminal observation: %w", err)
		}
	}

	if err := m.applyOperationState(ctx, tx, intent.operationID, intent.scope); err != nil {
		return Decision{}, err
	}

	switch outputState {
	case IntentUnresolved:
		return Decision{Accepted: true, Reason: IntentUnresolved}, nil
	case IntentCancelling:
		reason := ReasonStopNotObserved
		if !hasObservation {
			reason = ReasonNoObservation
		}
		if err := m.cancelUnconfirmedAudit(ctx, tx, intent, attemptID, observationID, input, reason); err != nil {
			return Decision{}, err
		}
		return Decision{Accepted: true, Reason: IntentCancelling}, nil
	}
	if err := m.outcomeAudit(ctx, tx, intent, attemptID, observationID, input, outputState); err != nil {
		return Decision{}, err
	}
	return Decision{Accepted: true, Reason: outputState}, nil
}

func (m *Manager) recordStale(ctx context.Context, tx *sql.Tx, intent intentRow, attemptID string, input ResultInput) error {
	reading := readingOf(input)
	if reading.probe != "" && reading.observed != "" {
		id, err := newID("observation")
		if err != nil {
			return err
		}
		reading.satisfies = false
		if err := m.insertObservation(ctx, tx, id, intent.intentID, attemptID, reading, input); err != nil {
			return err
		}
	}
	return m.insertStaleAudit(ctx, tx, intent, attemptID, input, ReasonStaleFence)
}

type reading struct {
	probe           string
	observed        string
	satisfies       bool
	reported        bool
	digest          string
	exitStatus      int32
	stdout          string
	stderr          string
	stdoutTruncated bool
	stderrTruncated bool
}

func readingOf(input ResultInput) reading {
	if reported := input.Observation; reported != nil {
		return reading{
			probe:           bounded(reported.Probe, maxProbeLength),
			observed:        bounded(reported.ObservedState, maxObservedLength),
			satisfies:       reported.Satisfies,
			reported:        true,
			digest:          reported.EvidenceDigest,
			exitStatus:      reported.ExitStatus,
			stdout:          string(reported.Stdout),
			stderr:          string(reported.Stderr),
			stdoutTruncated: reported.StdoutTruncated,
			stderrTruncated: reported.StderrTruncated,
		}
	}
	return reading{
		probe:           bounded(input.Probe, maxProbeLength),
		observed:        bounded(input.ObservedState, maxObservedLength),
		exitStatus:      input.ExitStatus,
		stdout:          string(input.Stdout),
		stderr:          string(input.Stderr),
		stdoutTruncated: input.StdoutTruncated,
		stderrTruncated: input.StderrTruncated,
	}
}

func (r reading) applied(intent intentRow) bool {
	if r.probe == "" || r.observed == "" || r.probe != intent.probe {
		return false
	}
	if r.reported {
		return r.satisfies
	}
	return effect.Satisfies(intent.probe, intent.desiredState, r.observed)
}

func (r reading) evidence(attemptID string, input ResultInput) string {
	if r.reported && r.digest != "" {
		return r.digest
	}
	return evidenceDigest(attemptID, input)
}

func (m *Manager) insertObservation(ctx context.Context, tx *sql.Tx, observationID, intentID, attemptID string, reading reading, input ResultInput) error {
	query := store.Bind(m.engine, "INSERT INTO observation (observation_id, intent_id, attempt_id, source, probe, observed_state, exit_status, stdout, stderr, stdout_truncated, stderr_truncated, satisfies_success, evidence_digest, observed_at, terminal) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP(6), ?)")
	if _, err := tx.ExecContext(ctx, query, observationID, intentID, attemptID, observationSource(input), reading.probe, reading.observed,
		reading.exitStatus, reading.stdout, reading.stderr, reading.stdoutTruncated, reading.stderrTruncated,
		reading.satisfies, reading.evidence(attemptID, input), false); err != nil {
		return fmt.Errorf("attempt: cannot record the observation: %w", err)
	}
	return nil
}

func (m *Manager) insertStaleAudit(ctx context.Context, tx *sql.Tx, intent intentRow, attemptID string, input ResultInput, reason string) error {
	return audit.Append(ctx, tx, m.engine, audit.Event{
		Actor:           input.AgentID,
		Effective:       input.AgentID,
		Scope:           intent.scope,
		Action:          actionStaleResult,
		ObjectType:      objectIntent,
		ObjectID:        intent.intentID,
		NewState:        intent.state,
		ControllerEpoch: m.epochValue(),
		Detail: map[string]any{
			"operation_id":  intent.operationID,
			"attempt_id":    attemptID,
			"fence":         input.Fence,
			"current_fence": intent.fence,
			"probe":         readingOf(input).probe,
			"reason":        reason,
		},
		CorrelationID: input.CorrelationID,
	})
}

func (m *Manager) outcomeAudit(ctx context.Context, tx *sql.Tx, intent intentRow, attemptID, observationID string, input ResultInput, outputState string) error {
	action := actionIntentCompleted
	switch outputState {
	case IntentFailed:
		action = actionIntentFailed
	case IntentCancelled:
		action = actionIntentCancelled
	}
	detail := map[string]any{
		"operation_id": intent.operationID,
		"attempt_id":   attemptID,
		"fence":        input.Fence,
		"probe":        bounded(input.Probe, maxProbeLength),
		"outcome":      input.Outcome,
	}
	if observationID != "" {
		detail["observation_id"] = observationID
	}
	if input.RefusalKind != "" {
		detail["refusal_kind"] = input.RefusalKind
	}
	if input.Operation != "" {
		detail["operation"] = bounded(input.Operation, maxOperationLength)
	}
	if input.Command != "" {
		detail["command"] = bounded(input.Command, maxCommandLength)
	}
	if input.MissingList != "" {
		detail["missing_list"] = bounded(input.MissingList, maxAccountLength)
	}
	if input.Reason != "" {
		detail["reason"] = bounded(input.Reason, maxObservedLength)
	}
	if input.ExitStatus != 0 || len(input.Stdout) > 0 || len(input.Stderr) > 0 {
		detail["exit_status"] = input.ExitStatus
		detail["stdout"] = string(input.Stdout)
		detail["stderr"] = string(input.Stderr)
		detail["stdout_truncated"] = input.StdoutTruncated
		detail["stderr_truncated"] = input.StderrTruncated
	}
	if len(input.MissingPrivileges) > 0 {
		privileges := make([]string, 0, len(input.MissingPrivileges))
		for _, privilege := range input.MissingPrivileges {
			privileges = append(privileges, bounded(privilege, maxPrivilegeLength))
		}
		detail["missing_privileges"] = privileges
	}
	return audit.Append(ctx, tx, m.engine, audit.Event{
		Actor:           input.AgentID,
		Effective:       input.AgentID,
		Scope:           intent.scope,
		Action:          action,
		ObjectType:      objectIntent,
		ObjectID:        intent.intentID,
		PrevState:       intent.state,
		NewState:        outputState,
		ControllerEpoch: m.epochValue(),
		Detail:          detail,
		CorrelationID:   input.CorrelationID,
	})
}

func (m *Manager) cancelUnconfirmedAudit(ctx context.Context, tx *sql.Tx, intent intentRow, attemptID, observationID string, input ResultInput, reason string) error {
	detail := map[string]any{
		"operation_id": intent.operationID,
		"attempt_id":   attemptID,
		"fence":        input.Fence,
		"probe":        bounded(input.Probe, maxProbeLength),
		"observed":     bounded(input.ObservedState, maxObservedLength),
		"reason":       reason,
	}
	if observationID != "" {
		detail["observation_id"] = observationID
	}
	return audit.Append(ctx, tx, m.engine, audit.Event{
		Actor:           input.AgentID,
		Effective:       input.AgentID,
		Scope:           intent.scope,
		Action:          actionCancelUnconfirmed,
		ObjectType:      objectIntent,
		ObjectID:        intent.intentID,
		PrevState:       intent.state,
		NewState:        IntentCancelling,
		ControllerEpoch: m.epochValue(),
		Detail:          detail,
		CorrelationID:   input.CorrelationID,
	})
}

func (m *Manager) intentHeld(ctx context.Context, tx *sql.Tx, intentID, holder string, fence int64) (bool, error) {
	query := store.Bind(m.engine, "SELECT count(*) FROM target_intent WHERE intent_id = ? AND holder = ? AND fence = ? AND state IN ('claimed', 'executing', 'unresolved', 'cancelling')")
	var found int
	if err := tx.QueryRowContext(ctx, query, intentID, holder, fence).Scan(&found); err != nil {
		return false, fmt.Errorf("attempt: cannot read the target intent holder: %w", err)
	}
	return found == 1, nil
}

func (m *Manager) lockIntent(ctx context.Context, tx *sql.Tx, intentID string) (intentRow, bool, error) {
	query := store.Bind(m.engine, `SELECT t.step_id, s.operation_id, o.scope, o.state, t.target_ref, t.service, t.host, t.desired_state, t.success_probe, t.effect_class, t.state, t.fence, t.holder
FROM target_intent t
JOIN operation_step s ON s.step_id = t.step_id
JOIN operation o ON o.operation_id = s.operation_id
WHERE t.intent_id = ?
FOR UPDATE OF t`)
	var row intentRow
	row.intentID = intentID
	err := tx.QueryRowContext(ctx, query, intentID).Scan(
		&row.stepID, &row.operationID, &row.scope, &row.operationState, &row.targetRef, &row.service, &row.host,
		&row.desiredState, &row.probe, &row.effectClass, &row.state, &row.fence, &row.holder,
	)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return intentRow{}, false, nil
	case err != nil:
		return intentRow{}, false, fmt.Errorf("attempt: cannot read the target intent: %w", err)
	}
	return row, true, nil
}

type reconciliation struct {
	id        string
	name      string
	dependsOn []string
	counts    map[string]int
	notRun    []string
	current   string
	state     string
}

func (m *Manager) applyOperationState(ctx context.Context, tx *sql.Tx, operationID, scope string) error {
	state, _, err := m.reconcile(ctx, tx, operationID, scope)
	if err != nil {
		return err
	}
	return m.writeOperationState(ctx, tx, operationID, state)
}

func (m *Manager) writeOperationState(ctx context.Context, tx *sql.Tx, operationID, state string) error {
	query := store.Bind(m.engine, "UPDATE operation SET state = ?, terminal_at = CASE WHEN ? IN ('completed', 'failed', 'cancelled') THEN CURRENT_TIMESTAMP(6) ELSE NULL END WHERE operation_id = ?")
	if _, err := tx.ExecContext(ctx, query, state, state, operationID); err != nil {
		return fmt.Errorf("attempt: cannot record the operation state: %w", err)
	}
	return nil
}

func (m *Manager) reconcile(ctx context.Context, tx *sql.Tx, operationID, scope string) (string, bool, error) {
	stepQuery := store.Bind(m.engine, "SELECT step_id, name, state, depends_on FROM operation_step WHERE operation_id = ? ORDER BY ordinal")
	rows, err := tx.QueryContext(ctx, stepQuery, operationID)
	if err != nil {
		return "", false, fmt.Errorf("attempt: cannot read the operation steps: %w", err)
	}
	steps := make([]*reconciliation, 0, 4)
	byName := map[string]*reconciliation{}
	byID := map[string]*reconciliation{}
	for rows.Next() {
		step := &reconciliation{counts: map[string]int{}}
		var dependsOn string
		if err := rows.Scan(&step.id, &step.name, &step.current, &dependsOn); err != nil {
			_ = rows.Close()
			return "", false, fmt.Errorf("attempt: cannot read an operation step: %w", err)
		}
		if err := json.Unmarshal([]byte(dependsOn), &step.dependsOn); err != nil {
			_ = rows.Close()
			return "", false, fmt.Errorf("attempt: cannot decode the step dependencies: %w", err)
		}
		steps = append(steps, step)
		byName[step.name] = step
		byID[step.id] = step
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return "", false, fmt.Errorf("attempt: cannot read the operation steps: %w", err)
	}
	if err := rows.Close(); err != nil {
		return "", false, fmt.Errorf("attempt: cannot close the operation steps: %w", err)
	}

	intentQuery := store.Bind(m.engine, "SELECT t.intent_id, t.step_id, t.state FROM target_intent t JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ?")
	intents, err := tx.QueryContext(ctx, intentQuery, operationID)
	if err != nil {
		return "", false, fmt.Errorf("attempt: cannot read the operation intents: %w", err)
	}
	totals := map[string]int{}
	for intents.Next() {
		var intentID, stepID, state string
		if err := intents.Scan(&intentID, &stepID, &state); err != nil {
			_ = intents.Close()
			return "", false, fmt.Errorf("attempt: cannot read an operation intent: %w", err)
		}
		step, found := byID[stepID]
		if !found {
			continue
		}
		step.counts[state]++
		totals[state]++
		if state == IntentNotRunState {
			step.notRun = append(step.notRun, intentID)
		}
	}
	if err := intents.Err(); err != nil {
		_ = intents.Close()
		return "", false, fmt.Errorf("attempt: cannot read the operation intents: %w", err)
	}
	if err := intents.Close(); err != nil {
		return "", false, fmt.Errorf("attempt: cannot close the operation intents: %w", err)
	}

	for _, step := range steps {
		step.state = deriveState(step.counts)
		if step.current == StateBlocked && step.state != IntentFailed && step.state != IntentUnresolved {
			step.state = StateBlocked
		}
	}
	for changed := true; changed; {
		changed = false
		for _, step := range steps {
			if step.state != StateRunning && step.state != IntentNotRunState {
				continue
			}
			if !blockedBy(step, byName) {
				continue
			}
			step.state = StateBlocked
			changed = true
		}
	}

	for _, step := range steps {
		if step.state != StateBlocked {
			continue
		}
		for _, intentID := range step.notRun {
			if err := m.cancelNeverStarted(ctx, tx, intentID, operationID, scope); err != nil {
				return "", false, err
			}
			totals[IntentNotRunState]--
			totals[IntentCancelled]++
		}
	}

	updateStep := store.Bind(m.engine, "UPDATE operation_step SET state = ? WHERE step_id = ?")
	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, updateStep, step.state, step.id); err != nil {
			return "", false, fmt.Errorf("attempt: cannot record the step state: %w", err)
		}
	}
	return deriveState(totals), totals[IntentCancelling] > 0, nil
}

func blockedBy(step *reconciliation, byName map[string]*reconciliation) bool {
	for _, name := range step.dependsOn {
		dependency, found := byName[name]
		if !found {
			continue
		}
		switch dependency.state {
		case IntentFailed, IntentUnresolved, IntentCancelled, StateBlocked:
			return true
		}
	}
	return false
}

func (m *Manager) cancelNeverStarted(ctx context.Context, tx *sql.Tx, intentID, operationID, scope string) error {
	query := store.Bind(m.engine, "UPDATE target_intent SET state = ? WHERE intent_id = ? AND state = ?")
	result, err := tx.ExecContext(ctx, query, IntentCancelled, intentID, IntentNotRunState)
	if err != nil {
		return fmt.Errorf("attempt: cannot cancel an intent that never ran: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("attempt: cannot read the intent cancellation: %w", err)
	}
	if affected != 1 {
		return nil
	}
	return audit.Append(ctx, tx, m.engine, audit.Event{
		Actor:           auditActor,
		Effective:       auditActor,
		Scope:           scope,
		Action:          actionIntentCancelled,
		ObjectType:      objectIntent,
		ObjectID:        intentID,
		PrevState:       IntentNotRunState,
		NewState:        IntentCancelled,
		ControllerEpoch: m.epochValue(),
		Detail: map[string]any{
			"operation_id": operationID,
			"reason":       ReasonStepBlocked,
		},
	})
}

func deriveState(counts map[string]int) string {
	total := 0
	for _, count := range counts {
		total += count
	}
	if counts[IntentFailed] > 0 {
		return IntentFailed
	}
	if counts[IntentUnresolved] > 0 {
		return IntentUnresolved
	}
	if counts[IntentCancelling] > 0 {
		return IntentUnresolved
	}
	if total > 0 && counts[IntentCancelled] == total {
		return IntentCancelled
	}
	if total > 0 && counts[IntentCompleted] == total {
		return IntentCompleted
	}
	if total > 0 && counts[IntentCompleted]+counts[IntentCancelled] == total {
		return IntentUnresolved
	}
	return StateRunning
}

type Evidence struct {
	AttemptID           string   `json:"attempt_id"`
	Fence               int64    `json:"fence"`
	Outcome             string   `json:"outcome"`
	RefusalKind         string   `json:"refusal_kind"`
	Probe               string   `json:"probe"`
	ObservedState       string   `json:"observed_state"`
	MissingPrivileges   []string `json:"missing_privileges"`
	EffectivePrivileges []string `json:"effective_privileges"`
	Operation           string   `json:"operation"`
	Command             string   `json:"command"`
	MissingList         string   `json:"missing_list"`
	ExitStatus          int32    `json:"exit_status"`
	Stdout              string   `json:"stdout"`
	Stderr              string   `json:"stderr"`
	StdoutTruncated     bool     `json:"stdout_truncated"`
	StderrTruncated     bool     `json:"stderr_truncated"`
}

func (e Evidence) Digest() string {
	encoded, err := json.Marshal(e)
	if err != nil {
		return ""
	}
	return digestOf(encoded)
}

func evidenceDigest(attemptID string, input ResultInput) string {
	return Evidence{
		AttemptID:           attemptID,
		Fence:               input.Fence,
		Outcome:             input.Outcome,
		RefusalKind:         input.RefusalKind,
		Probe:               input.Probe,
		ObservedState:       input.ObservedState,
		MissingPrivileges:   input.MissingPrivileges,
		EffectivePrivileges: input.EffectivePrivileges,
		Operation:           input.Operation,
		Command:             input.Command,
		MissingList:         input.MissingList,
		ExitStatus:          input.ExitStatus,
		Stdout:              string(input.Stdout),
		Stderr:              string(input.Stderr),
		StdoutTruncated:     input.StdoutTruncated,
		StderrTruncated:     input.StderrTruncated,
	}.Digest()
}

func refusalRecord(input ResultInput) bool {
	if input.RefusalKind == "" {
		return input.Operation == "" && input.Command == "" && input.MissingList == ""
	}
	if input.RefusalKind != effect.RefusalPolicyRefused {
		return input.MissingList == ""
	}
	if input.Operation == "" {
		return false
	}
	if input.Command == "" {
		return input.MissingList == "" && observationSource(input) != SourceManager
	}
	return input.MissingList != ""
}

func listingRead(observed string) bool {
	switch observed {
	case effect.StateListed, effect.StateNoEffectivePrivileges, effect.StateListingUnreadable:
		return true
	}
	return false
}

func bounded(value string, limit int) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) <= limit {
		return trimmed
	}
	return trimmed[:limit]
}

func observationSource(input ResultInput) string {
	if input.Source == "" {
		return SourceAgent
	}
	return input.Source
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}
