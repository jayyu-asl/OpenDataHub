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
)

var terminalIntents = map[string]struct{}{
	IntentCompleted: {},
	IntentFailed:    {},
	"cancelled":     {},
}

func (m *Manager) Result(ctx context.Context, input ResultInput) (Decision, error) {
	agentID := strings.TrimSpace(input.AgentID)
	attemptID := strings.TrimSpace(input.AttemptID)
	if agentID == "" || attemptID == "" {
		return Decision{Reason: ReasonUnknownAttempt}, nil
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
	observed := bounded(input.ObservedState, maxObservedLength)
	probe := bounded(input.Probe, maxProbeLength)
	hasObservation := probe != "" && observed != ""
	satisfies := hasObservation && probe == intent.probe && effect.Satisfies(intent.probe, intent.desiredState, observed)

	observationID := ""
	if hasObservation {
		id, err := newID("observation")
		if err != nil {
			return Decision{}, err
		}
		if err := m.insertObservation(ctx, tx, id, intent.intentID, attemptID, probe, observed, satisfies, input); err != nil {
			return Decision{}, err
		}
		observationID = id
	}

	outputState := IntentUnresolved
	switch {
	case input.Outcome == effect.OutcomeFailed:
		outputState = IntentFailed
	case satisfies:
		outputState = IntentCompleted
	}

	terminal := ""
	if outputState == IntentCompleted {
		terminal = observationID
	}
	query := store.Bind(m.engine, "UPDATE target_intent SET state = ?, terminal_observation_id = ? WHERE intent_id = ? AND holder = ? AND fence = ? AND state IN ('claimed', 'executing', 'unresolved')")
	result, err := tx.ExecContext(ctx, query, outputState, nullable(terminal), intent.intentID, input.AgentID, input.Fence)
	if err != nil {
		return Decision{}, fmt.Errorf("attempt: cannot record the intent outcome: %w", err)
	}
	applied, err := result.RowsAffected()
	if err != nil {
		return Decision{}, fmt.Errorf("attempt: cannot read the intent outcome: %w", err)
	}
	if applied != 1 {
		if err := m.insertStaleAudit(ctx, tx, intent, attemptID, input, "fence_moved"); err != nil {
			return Decision{}, err
		}
		return Decision{Accepted: true, Reason: ReasonStaleFence}, nil
	}

	attemptUpdate := store.Bind(m.engine, "UPDATE attempt SET state = ?, refusal_kind = ?, result_at = CURRENT_TIMESTAMP(6) WHERE attempt_id = ? AND fence = ? AND state IN ('issued', 'acked')")
	if _, err := tx.ExecContext(ctx, attemptUpdate, AttemptResultReceived, input.RefusalKind, attemptID, input.Fence); err != nil {
		return Decision{}, fmt.Errorf("attempt: cannot record the result: %w", err)
	}

	if outputState == IntentCompleted && observationID != "" {
		terminal := store.Bind(m.engine, "UPDATE observation SET terminal = ? WHERE observation_id = ?")
		if _, err := tx.ExecContext(ctx, terminal, true, observationID); err != nil {
			return Decision{}, fmt.Errorf("attempt: cannot mark the terminal observation: %w", err)
		}
	}

	if err := m.applyOperationState(ctx, tx, intent.operationID); err != nil {
		return Decision{}, err
	}

	if outputState == IntentUnresolved {
		return Decision{Accepted: true, Reason: IntentUnresolved}, nil
	}
	if err := m.outcomeAudit(ctx, tx, intent, attemptID, observationID, input, outputState); err != nil {
		return Decision{}, err
	}
	return Decision{Accepted: true, Reason: outputState}, nil
}

func (m *Manager) recordStale(ctx context.Context, tx *sql.Tx, intent intentRow, attemptID string, input ResultInput) error {
	probe := bounded(input.Probe, maxProbeLength)
	observed := bounded(input.ObservedState, maxObservedLength)
	if probe != "" && observed != "" {
		id, err := newID("observation")
		if err != nil {
			return err
		}
		if err := m.insertObservation(ctx, tx, id, intent.intentID, attemptID, probe, observed, false, input); err != nil {
			return err
		}
	}
	return m.insertStaleAudit(ctx, tx, intent, attemptID, input, ReasonStaleFence)
}

func (m *Manager) insertObservation(ctx context.Context, tx *sql.Tx, observationID, intentID, attemptID, probe, observed string, satisfies bool, input ResultInput) error {
	query := store.Bind(m.engine, "INSERT INTO observation (observation_id, intent_id, attempt_id, source, probe, observed_state, satisfies_success, evidence_digest, observed_at, terminal) VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP(6), ?)")
	if _, err := tx.ExecContext(ctx, query, observationID, intentID, attemptID, observationSourceAgent, probe, observed, satisfies, evidenceDigest(attemptID, input), false); err != nil {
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
			"probe":         bounded(input.Probe, maxProbeLength),
			"reason":        reason,
		},
		CorrelationID: input.CorrelationID,
	})
}

func (m *Manager) outcomeAudit(ctx context.Context, tx *sql.Tx, intent intentRow, attemptID, observationID string, input ResultInput, outputState string) error {
	action := actionIntentCompleted
	if outputState == IntentFailed {
		action = actionIntentFailed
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

func (m *Manager) applyOperationState(ctx context.Context, tx *sql.Tx, operationID string) error {
	query := store.Bind(m.engine, `SELECT t.step_id, t.state FROM target_intent t JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ?`)
	rows, err := tx.QueryContext(ctx, query, operationID)
	if err != nil {
		return fmt.Errorf("attempt: cannot read the operation intents: %w", err)
	}
	counts := map[string]map[string]int{}
	for rows.Next() {
		var stepID, state string
		if err := rows.Scan(&stepID, &state); err != nil {
			_ = rows.Close()
			return fmt.Errorf("attempt: cannot read an operation intent: %w", err)
		}
		if counts[stepID] == nil {
			counts[stepID] = map[string]int{}
		}
		counts[stepID][state]++
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("attempt: cannot read the operation intents: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("attempt: cannot close the operation intents: %w", err)
	}

	updateStep := store.Bind(m.engine, "UPDATE operation_step SET state = ? WHERE step_id = ?")
	stepStates := make([]string, 0, len(counts))
	for stepID, byState := range counts {
		state := deriveState(byState)
		stepStates = append(stepStates, state)
		if _, err := tx.ExecContext(ctx, updateStep, state, stepID); err != nil {
			return fmt.Errorf("attempt: cannot record the step state: %w", err)
		}
	}

	totals := map[string]int{}
	for _, state := range stepStates {
		totals[state]++
	}
	state := deriveState(totals)
	updateOperation := store.Bind(m.engine, "UPDATE operation SET state = ?, terminal_at = CASE WHEN ? IN ('completed', 'failed') THEN CURRENT_TIMESTAMP(6) ELSE NULL END WHERE operation_id = ?")
	if _, err := tx.ExecContext(ctx, updateOperation, state, state, operationID); err != nil {
		return fmt.Errorf("attempt: cannot record the operation state: %w", err)
	}
	return nil
}

func deriveState(counts map[string]int) string {
	if counts[IntentFailed] > 0 {
		return IntentFailed
	}
	if counts[IntentUnresolved] > 0 {
		return IntentUnresolved
	}
	if counts[IntentCompleted] > 0 {
		total := 0
		for _, count := range counts {
			total += count
		}
		if counts[IntentCompleted] == total {
			return IntentCompleted
		}
	}
	return StateRunning
}

func evidenceDigest(attemptID string, input ResultInput) string {
	encoded, err := json.Marshal(map[string]any{
		"attempt_id":         attemptID,
		"fence":              input.Fence,
		"outcome":            input.Outcome,
		"refusal_kind":       input.RefusalKind,
		"probe":              input.Probe,
		"observed_state":     input.ObservedState,
		"missing_privileges": input.MissingPrivileges,
	})
	if err != nil {
		return ""
	}
	return digestOf(encoded)
}

func bounded(value string, limit int) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) <= limit {
		return trimmed
	}
	return trimmed[:limit]
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}
