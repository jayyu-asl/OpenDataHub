package attempt

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

func (m *Manager) Ack(ctx context.Context, agentID, attemptID string, fence int64) (Decision, error) {
	agentID = strings.TrimSpace(agentID)
	attemptID = strings.TrimSpace(attemptID)
	if agentID == "" || attemptID == "" {
		return Decision{Reason: ReasonUnknownAttempt}, nil
	}
	if !m.holds() {
		return Decision{Reason: ReasonEpochNotHeld}, nil
	}

	var decision Decision
	err := m.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		intentID, state, found, err := m.readAttempt(ctx, tx, attemptID, fence)
		if err != nil {
			return err
		}
		if !found {
			decision = Decision{Reason: ReasonUnknownAttempt}
			return nil
		}
		held, err := m.holdsIntent(ctx, tx, intentID, agentID, fence)
		if err != nil {
			return err
		}
		if !held {
			decision = Decision{Reason: ReasonAuthorityLost}
			return nil
		}

		switch state {
		case AttemptAcked, AttemptResultReceived:
			decision = Decision{Accepted: true, Reason: ReasonAlreadyRecorded}
			return nil
		case AttemptIssued:
		default:
			decision = Decision{Reason: ReasonAuthorityLost}
			return nil
		}

		query := store.Bind(m.engine, "UPDATE attempt SET state = ?, acked_at = CURRENT_TIMESTAMP(6) WHERE attempt_id = ? AND fence = ? AND state = ?")
		result, err := tx.ExecContext(ctx, query, AttemptAcked, attemptID, fence, AttemptIssued)
		if err != nil {
			return fmt.Errorf("attempt: cannot acknowledge the attempt: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("attempt: cannot read the acknowledgement: %w", err)
		}
		if affected != 1 {
			decision = Decision{Reason: ReasonAuthorityLost}
			return nil
		}
		decision = Decision{Accepted: true}
		return nil
	})
	if err != nil {
		return Decision{}, err
	}
	return decision, nil
}

func (m *Manager) RenewLease(ctx context.Context, agentID, attemptID string, fence int64) (Renewal, error) {
	agentID = strings.TrimSpace(agentID)
	attemptID = strings.TrimSpace(attemptID)
	if agentID == "" || attemptID == "" {
		return Renewal{Reason: ReasonUnknownAttempt}, nil
	}
	if !m.holds() {
		return Renewal{Reason: ReasonEpochNotHeld}, nil
	}

	var renewal Renewal
	err := m.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		intentID, state, found, err := m.readAttempt(ctx, tx, attemptID, fence)
		if err != nil {
			return err
		}
		if !found {
			renewal = Renewal{Reason: ReasonUnknownAttempt}
			return nil
		}
		if state != AttemptIssued && state != AttemptAcked {
			renewal = Renewal{Reason: ReasonAuthorityLost}
			return nil
		}

		query := store.Bind(m.engine, "UPDATE target_intent SET heartbeat_at = CURRENT_TIMESTAMP(6), lease_expires_at = "+m.leaseExpression()+" WHERE intent_id = ? AND holder = ? AND fence = ? AND state IN ('claimed', 'executing', 'cancelling')")
		result, err := tx.ExecContext(ctx, query, intentID, agentID, fence)
		if err != nil {
			return fmt.Errorf("attempt: cannot renew the attempt lease: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("attempt: cannot read the lease renewal: %w", err)
		}
		if affected != 1 {
			renewal = Renewal{Reason: ReasonAuthorityLost}
			return nil
		}

		read := store.Bind(m.engine, "SELECT lease_expires_at, cancel_requested_at FROM target_intent WHERE intent_id = ?")
		var leaseExpires, cancelRequested sql.NullTime
		if err := tx.QueryRowContext(ctx, read, intentID).Scan(&leaseExpires, &cancelRequested); err != nil {
			return fmt.Errorf("attempt: cannot read the renewed lease: %w", err)
		}
		if !leaseExpires.Valid {
			return fmt.Errorf("attempt: the renewed lease carries no expiry")
		}
		renewal = Renewal{Accepted: true, LeaseExpiresAt: leaseExpires.Time.UTC(), CancelRequested: cancelRequested.Valid}
		return nil
	})
	if err != nil {
		return Renewal{}, err
	}
	return renewal, nil
}

func (m *Manager) SweepExpired(ctx context.Context) (int, error) {
	if !m.holds() {
		return 0, nil
	}

	swept := 0
	err := m.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		query := store.Bind(m.engine, `SELECT t.intent_id, t.fence, s.operation_id, o.scope
FROM target_intent t
JOIN operation_step s ON s.step_id = t.step_id
JOIN operation o ON o.operation_id = s.operation_id
WHERE t.state IN ('claimed', 'executing')
  AND t.lease_expires_at IS NOT NULL
  AND t.lease_expires_at < CURRENT_TIMESTAMP(6)
  AND o.state IN ('approved', 'running', 'unresolved')
ORDER BY t.intent_id
LIMIT ?
FOR UPDATE OF t SKIP LOCKED`)
		rows, err := tx.QueryContext(ctx, query, sweepBatch)
		if err != nil {
			return fmt.Errorf("attempt: cannot read the expired leases: %w", err)
		}
		type expired struct {
			intentID    string
			operationID string
			scope       string
			fence       int64
		}
		batch := make([]expired, 0, sweepBatch)
		for rows.Next() {
			var row expired
			if err := rows.Scan(&row.intentID, &row.fence, &row.operationID, &row.scope); err != nil {
				_ = rows.Close()
				return fmt.Errorf("attempt: cannot read an expired lease: %w", err)
			}
			batch = append(batch, row)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("attempt: cannot read the expired leases: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("attempt: cannot close the expired leases: %w", err)
		}

		for _, row := range batch {
			released, abandoned, abandonedState, err := m.release(ctx, tx, row.intentID, row.fence)
			if err != nil {
				return err
			}
			if !released {
				continue
			}
			swept++
			if err := audit.Append(ctx, tx, m.engine, audit.Event{
				Actor:           auditActor,
				Effective:       auditActor,
				Scope:           row.scope,
				Action:          actionLeaseExpired,
				ObjectType:      objectIntent,
				ObjectID:        row.intentID,
				PrevState:       IntentExecuting,
				NewState:        IntentUnresolved,
				ControllerEpoch: m.epochValue(),
				Detail: map[string]any{
					"operation_id": row.operationID,
					"fence":        row.fence,
				},
			}); err != nil {
				return err
			}
			if abandoned != "" {
				if err := audit.Append(ctx, tx, m.engine, audit.Event{
					Actor:           auditActor,
					Effective:       auditActor,
					Scope:           row.scope,
					Action:          actionAttemptAbandoned,
					ObjectType:      objectAttempt,
					ObjectID:        abandoned,
					PrevState:       abandonedState,
					NewState:        AttemptAbandoned,
					ControllerEpoch: m.epochValue(),
					Detail: map[string]any{
						"intent_id": row.intentID,
						"fence":     row.fence,
					},
				}); err != nil {
					return err
				}
			}
			if err := m.applyOperationState(ctx, tx, row.operationID, row.scope); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return swept, nil
}

func (m *Manager) RunSweeper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultLease / 4
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := m.SweepExpired(ctx); err != nil && ctx.Err() == nil {
				slog.Error("attempt: cannot sweep the expired attempt leases", "error", err)
			}
		}
	}
}

func (m *Manager) release(ctx context.Context, tx *sql.Tx, intentID string, fence int64) (bool, string, string, error) {
	query := store.Bind(m.engine, "UPDATE target_intent SET state = ?, lease_expires_at = NULL, heartbeat_at = NULL WHERE intent_id = ? AND fence = ? AND state IN ('claimed', 'executing')")
	result, err := tx.ExecContext(ctx, query, IntentUnresolved, intentID, fence)
	if err != nil {
		return false, "", "", fmt.Errorf("attempt: cannot release the expired lease: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, "", "", fmt.Errorf("attempt: cannot read the lease release: %w", err)
	}
	if affected != 1 {
		return false, "", "", nil
	}

	read := store.Bind(m.engine, "SELECT attempt_id, state FROM attempt WHERE intent_id = ? AND fence = ? AND state IN ('issued', 'acked')")
	var attemptID, attemptState string
	err = tx.QueryRowContext(ctx, read, intentID, fence).Scan(&attemptID, &attemptState)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return true, "", "", nil
	case err != nil:
		return false, "", "", fmt.Errorf("attempt: cannot read the abandoned attempt: %w", err)
	}

	abandon := store.Bind(m.engine, "UPDATE attempt SET state = ? WHERE attempt_id = ? AND state IN ('issued', 'acked')")
	if _, err := tx.ExecContext(ctx, abandon, AttemptAbandoned, attemptID); err != nil {
		return false, "", "", fmt.Errorf("attempt: cannot abandon the attempt: %w", err)
	}
	return true, attemptID, attemptState, nil
}

func (m *Manager) readAttempt(ctx context.Context, tx *sql.Tx, attemptID string, fence int64) (string, string, bool, error) {
	query := store.Bind(m.engine, "SELECT intent_id, state FROM attempt WHERE attempt_id = ? AND fence = ?")
	var intentID, state string
	err := tx.QueryRowContext(ctx, query, attemptID, fence).Scan(&intentID, &state)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", "", false, nil
	case err != nil:
		return "", "", false, fmt.Errorf("attempt: cannot read the attempt: %w", err)
	}
	return intentID, state, true, nil
}

func (m *Manager) holdsIntent(ctx context.Context, tx *sql.Tx, intentID, agentID string, fence int64) (bool, error) {
	query := store.Bind(m.engine, "SELECT holder, fence FROM target_intent WHERE intent_id = ?")
	var holder sql.NullString
	var held int64
	err := tx.QueryRowContext(ctx, query, intentID).Scan(&holder, &held)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("attempt: cannot read the target intent holder: %w", err)
	}
	return holder.Valid && holder.String == agentID && held == fence, nil
}
