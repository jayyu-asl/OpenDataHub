package attempt

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

var (
	ErrOperationNotFound = errors.New("attempt: the operation is not recorded in this scope")
	ErrOperationTerminal = errors.New("attempt: the operation already reached a terminal state")
	ErrIntentNotFound    = errors.New("attempt: the target intent is not recorded in this operation")
	ErrIntentNotOpen     = errors.New("attempt: the target intent is not open for a decision")
	ErrDecisionUnknown   = errors.New("attempt: the decision is not one of retry, accept_failed, accept_cancelled")
)

type CancelInput struct {
	Scope         string
	OperationID   string
	Actor         string
	Effective     string
	CorrelationID string
}

type OperatorDecisionInput struct {
	Scope         string
	OperationID   string
	IntentID      string
	Decision      string
	Actor         string
	Effective     string
	CorrelationID string
}

type cancelRow struct {
	intentID string
	state    string
	fence    int64
}

func (m *Manager) Cancel(ctx context.Context, input CancelInput) error {
	scope := strings.TrimSpace(input.Scope)
	operationID := strings.TrimSpace(input.OperationID)
	if scope == "" || operationID == "" {
		return ErrOperationNotFound
	}

	return m.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		state, err := m.lockOperation(ctx, tx, scope, operationID)
		if err != nil {
			return err
		}
		if terminalOperation(state) {
			return ErrOperationTerminal
		}
		if state == StateCancelling {
			return nil
		}

		neverStarted, err := m.selectIntents(ctx, tx, operationID, IntentNotRunState)
		if err != nil {
			return err
		}
		open, err := m.selectIntents(ctx, tx, operationID, IntentClaimed, IntentExecuting, IntentUnresolved)
		if err != nil {
			return err
		}

		for _, row := range neverStarted {
			if err := m.cancelWithAudit(ctx, tx, row, scope, operationID, input, ReasonNeverStarted); err != nil {
				return err
			}
		}
		for _, row := range open {
			if err := m.requestCancel(ctx, tx, row, scope, operationID, input); err != nil {
				return err
			}
		}

		derived, cancelling, err := m.reconcile(ctx, tx, operationID, scope)
		if err != nil {
			return err
		}
		next := derived
		if cancelling {
			next = StateCancelling
		}
		if err := m.writeOperationState(ctx, tx, operationID, next); err != nil {
			return err
		}

		return audit.Append(ctx, tx, m.engine, audit.Event{
			Actor:           input.Actor,
			Effective:       input.Effective,
			Scope:           scope,
			Action:          actionOperationCancel,
			ObjectType:      objectOperation,
			ObjectID:        operationID,
			PrevState:       state,
			NewState:        next,
			ControllerEpoch: m.epochValue(),
			Detail: map[string]any{
				"never_started":   len(neverStarted),
				"cancel_held":     len(open),
				"operation_state": next,
			},
			CorrelationID: input.CorrelationID,
		})
	})
}

func (m *Manager) Decide(ctx context.Context, input OperatorDecisionInput) (string, error) {
	scope := strings.TrimSpace(input.Scope)
	operationID := strings.TrimSpace(input.OperationID)
	intentID := strings.TrimSpace(input.IntentID)
	decision := strings.TrimSpace(input.Decision)
	if !decisionKnown(decision) {
		return "", ErrDecisionUnknown
	}
	if scope == "" || operationID == "" || intentID == "" {
		return "", ErrIntentNotFound
	}

	state := ""
	err := m.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		row, found, err := m.lockScopedIntent(ctx, tx, scope, operationID, intentID)
		if err != nil {
			return err
		}
		if !found {
			return ErrIntentNotFound
		}
		if _, terminal := terminalIntents[row.state]; terminal {
			return ErrIntentNotOpen
		}
		if row.state != IntentUnresolved && row.state != IntentCancelling {
			return ErrIntentNotOpen
		}

		next := IntentCancelled
		switch decision {
		case DecisionRetry:
			next = IntentNotRunState
		case DecisionAcceptFailed:
			next = IntentFailed
		}

		query := store.Bind(m.engine, "UPDATE target_intent SET state = ?, holder = NULL, lease_expires_at = NULL, heartbeat_at = NULL, cancel_requested_at = NULL, terminal_observation_id = NULL WHERE intent_id = ? AND state = ?")
		result, err := tx.ExecContext(ctx, query, next, row.intentID, row.state)
		if err != nil {
			return fmt.Errorf("attempt: cannot record the operator decision: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("attempt: cannot read the operator decision: %w", err)
		}
		if affected != 1 {
			return ErrIntentNotOpen
		}

		if err := audit.Append(ctx, tx, m.engine, audit.Event{
			Actor:           input.Actor,
			Effective:       input.Effective,
			Scope:           scope,
			Action:          actionOperatorDecision,
			ObjectType:      objectIntent,
			ObjectID:        row.intentID,
			PrevState:       row.state,
			NewState:        next,
			ControllerEpoch: m.epochValue(),
			Detail: map[string]any{
				"decision":     decision,
				"operation_id": operationID,
				"fence":        row.fence,
			},
			CorrelationID: input.CorrelationID,
		}); err != nil {
			return err
		}

		if err := m.applyOperationState(ctx, tx, operationID, scope); err != nil {
			return err
		}
		state = next
		return nil
	})
	if err != nil {
		return "", err
	}
	return state, nil
}

func (m *Manager) lockOperation(ctx context.Context, tx *sql.Tx, scope, operationID string) (string, error) {
	query := store.Bind(m.engine, "SELECT state FROM operation WHERE operation_id = ? AND scope = ? FOR UPDATE")
	var state string
	err := tx.QueryRowContext(ctx, query, operationID, scope).Scan(&state)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", ErrOperationNotFound
	case err != nil:
		return "", fmt.Errorf("attempt: cannot read the operation: %w", err)
	}
	return state, nil
}

func (m *Manager) lockScopedIntent(ctx context.Context, tx *sql.Tx, scope, operationID, intentID string) (cancelRow, bool, error) {
	query := store.Bind(m.engine, `SELECT t.intent_id, t.state, t.fence
FROM target_intent t
JOIN operation_step s ON s.step_id = t.step_id
JOIN operation o ON o.operation_id = s.operation_id
WHERE t.intent_id = ? AND s.operation_id = ? AND o.scope = ?
FOR UPDATE OF t`)
	var row cancelRow
	err := tx.QueryRowContext(ctx, query, intentID, operationID, scope).Scan(&row.intentID, &row.state, &row.fence)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return cancelRow{}, false, nil
	case err != nil:
		return cancelRow{}, false, fmt.Errorf("attempt: cannot read the target intent: %w", err)
	}
	return row, true, nil
}

func (m *Manager) selectIntents(ctx context.Context, tx *sql.Tx, operationID string, states ...string) ([]cancelRow, error) {
	query := "SELECT t.intent_id, t.state, t.fence FROM target_intent t JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ? AND t.state IN (" + placeholders(len(states)) + ") ORDER BY t.intent_id FOR UPDATE OF t"
	arguments := make([]any, 0, len(states)+1)
	arguments = append(arguments, operationID)
	for _, state := range states {
		arguments = append(arguments, state)
	}
	rows, err := tx.QueryContext(ctx, store.Bind(m.engine, query), arguments...)
	if err != nil {
		return nil, fmt.Errorf("attempt: cannot read the operation intents: %w", err)
	}
	defer func() { _ = rows.Close() }()

	found := make([]cancelRow, 0, 4)
	for rows.Next() {
		var row cancelRow
		if err := rows.Scan(&row.intentID, &row.state, &row.fence); err != nil {
			return nil, fmt.Errorf("attempt: cannot read an operation intent: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("attempt: cannot read the operation intents: %w", err)
	}
	return found, nil
}

func (m *Manager) requestCancel(ctx context.Context, tx *sql.Tx, row cancelRow, scope, operationID string, input CancelInput) error {
	query := store.Bind(m.engine, "UPDATE target_intent SET state = ?, cancel_requested_at = CURRENT_TIMESTAMP(6) WHERE intent_id = ? AND state IN ('claimed', 'executing', 'unresolved')")
	result, err := tx.ExecContext(ctx, query, IntentCancelling, row.intentID)
	if err != nil {
		return fmt.Errorf("attempt: cannot request the cancellation: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("attempt: cannot read the cancellation request: %w", err)
	}
	if affected != 1 {
		return nil
	}
	return audit.Append(ctx, tx, m.engine, audit.Event{
		Actor:           input.Actor,
		Effective:       input.Effective,
		Scope:           scope,
		Action:          actionCancelRequested,
		ObjectType:      objectIntent,
		ObjectID:        row.intentID,
		PrevState:       row.state,
		NewState:        IntentCancelling,
		ControllerEpoch: m.epochValue(),
		Detail: map[string]any{
			"operation_id": operationID,
			"fence":        row.fence,
		},
		CorrelationID: input.CorrelationID,
	})
}

func (m *Manager) cancelWithAudit(ctx context.Context, tx *sql.Tx, row cancelRow, scope, operationID string, input CancelInput, reason string) error {
	query := store.Bind(m.engine, "UPDATE target_intent SET state = ?, cancel_requested_at = CURRENT_TIMESTAMP(6) WHERE intent_id = ? AND state = ?")
	result, err := tx.ExecContext(ctx, query, IntentCancelled, row.intentID, row.state)
	if err != nil {
		return fmt.Errorf("attempt: cannot cancel the target intent: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("attempt: cannot read the intent cancellation: %w", err)
	}
	if affected != 1 {
		return nil
	}
	return audit.Append(ctx, tx, m.engine, audit.Event{
		Actor:           input.Actor,
		Effective:       input.Effective,
		Scope:           scope,
		Action:          actionIntentCancelled,
		ObjectType:      objectIntent,
		ObjectID:        row.intentID,
		PrevState:       row.state,
		NewState:        IntentCancelled,
		ControllerEpoch: m.epochValue(),
		Detail: map[string]any{
			"operation_id": operationID,
			"fence":        row.fence,
			"reason":       reason,
		},
		CorrelationID: input.CorrelationID,
	})
}

func terminalOperation(state string) bool {
	switch state {
	case IntentCompleted, IntentFailed, IntentCancelled:
		return true
	}
	return false
}

func decisionKnown(decision string) bool {
	switch decision {
	case DecisionRetry, DecisionAcceptFailed, DecisionAcceptCancelled:
		return true
	}
	return false
}

func placeholders(count int) string {
	if count <= 0 {
		return "?"
	}
	marks := ""
	for index := 0; index < count; index++ {
		if index > 0 {
			marks += ", "
		}
		marks += "?"
	}
	return marks
}
