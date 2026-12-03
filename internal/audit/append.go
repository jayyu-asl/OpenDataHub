package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	appendAttempts     = 64
	appendBackoffStep  = 3 * time.Millisecond
	appendBackoffLimit = 20 * time.Millisecond
	appendSavepoint    = "odh_audit_append"
)

var secretTerms = []string{"password", "passphrase", "secret", "token", "privatekey", "credential"}

func Append(ctx context.Context, tx *sql.Tx, engine store.Engine, event Event) error {
	detail, err := storedDetail(event)
	if err != nil {
		return err
	}

	for attempt := 1; ; attempt++ {
		err = attemptAppend(ctx, tx, engine, event, detail)
		if err == nil {
			return nil
		}
		if !store.IsDuplicateKey(err) {
			return err
		}
		if attempt == appendAttempts {
			return fmt.Errorf("%w after %d attempts: %w", ErrAppendRace, appendAttempts, err)
		}
		if err := pause(ctx, attempt); err != nil {
			return err
		}
	}
}

func attemptAppend(ctx context.Context, tx *sql.Tx, engine store.Engine, event Event, detail []byte) error {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT "+appendSavepoint); err != nil {
		return fmt.Errorf("audit: cannot open a savepoint: %w", err)
	}
	err := insertRow(ctx, tx, engine, event, detail)
	if err != nil {
		if !store.IsDuplicateKey(err) {
			return err
		}
		if _, rollbackErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+appendSavepoint); rollbackErr != nil {
			return fmt.Errorf("audit: cannot unwind a losing append: %w", rollbackErr)
		}
	}
	if _, releaseErr := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+appendSavepoint); releaseErr != nil {
		return fmt.Errorf("audit: cannot close a savepoint: %w", releaseErr)
	}
	return err
}

func insertRow(ctx context.Context, tx *sql.Tx, engine store.Engine, event Event, detail []byte) error {
	occurredAt, err := transactionClock(ctx, tx)
	if err != nil {
		return err
	}
	previous, err := chainHead(ctx, tx)
	if err != nil {
		return err
	}

	row := chainRow{
		OccurredAt:      occurredAt,
		Actor:           event.Actor,
		Action:          event.Action,
		ObjectType:      event.ObjectType,
		ObjectID:        event.ObjectID,
		PrevState:       event.PrevState,
		NewState:        event.NewState,
		ControllerEpoch: event.ControllerEpoch,
		Detail:          string(detail),
		PrevHash:        previous,
	}

	query := store.Bind(engine, "INSERT INTO management_audit (occurred_at, actor, action, object_type, object_id, prev_state, new_state, controller_epoch, detail, prev_hash, row_hash) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
	_, err = tx.ExecContext(ctx, query,
		occurredAt,
		row.Actor,
		row.Action,
		row.ObjectType,
		row.ObjectID,
		nullText(row.PrevState),
		nullText(row.NewState),
		row.ControllerEpoch,
		row.Detail,
		row.PrevHash,
		row.hash(),
	)
	if err != nil {
		return fmt.Errorf("audit: cannot append to the chain: %w", err)
	}
	return nil
}

func transactionClock(ctx context.Context, tx *sql.Tx) (time.Time, error) {
	var now time.Time
	if err := tx.QueryRowContext(ctx, "SELECT CURRENT_TIMESTAMP(6)").Scan(&now); err != nil {
		return time.Time{}, fmt.Errorf("audit: cannot read the database clock: %w", err)
	}
	return now.UTC(), nil
}

func chainHead(ctx context.Context, tx *sql.Tx) (string, error) {
	var head string
	err := tx.QueryRowContext(ctx, "SELECT row_hash FROM management_audit ORDER BY audit_id DESC LIMIT 1").Scan(&head)
	switch {
	case err == nil:
		return head, nil
	case err == sql.ErrNoRows:
		return "", nil
	default:
		return "", fmt.Errorf("audit: cannot read the chain head: %w", err)
	}
}

func pause(ctx context.Context, attempt int) error {
	wait := time.Duration(attempt) * appendBackoffStep
	if wait > appendBackoffLimit {
		wait = appendBackoffLimit
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

func storedDetail(event Event) ([]byte, error) {
	if err := checkAttribution(event); err != nil {
		return nil, err
	}

	payload := make(map[string]any, len(event.Detail)+3)
	for key, value := range event.Detail {
		payload[key] = value
	}
	payload[detailEffective] = event.Effective
	payload[detailScope] = event.Scope
	payload[detailCorrelationID] = event.CorrelationID

	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDetailEncoding, err)
	}

	var document any
	if err := json.Unmarshal(encoded, &document); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDetailEncoding, err)
	}
	if path, found := secretPath("detail", document); found {
		return nil, fmt.Errorf("%w: %s", ErrSecretDetail, path)
	}
	return encoded, nil
}

func checkAttribution(event Event) error {
	fields := []struct {
		name  string
		value string
	}{
		{name: "actor", value: event.Actor},
		{name: "effective", value: event.Effective},
		{name: "scope", value: event.Scope},
		{name: "action", value: event.Action},
		{name: "object_type", value: event.ObjectType},
		{name: "object_id", value: event.ObjectID},
	}
	for _, field := range fields {
		if field.value == "" {
			return fmt.Errorf("%w: %s is empty", ErrUnattributable, field.name)
		}
	}
	return nil
}

func secretPath(path string, value any) (string, bool) {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if secretKey(key) {
				return path + "." + key, true
			}
		}
		for _, key := range keys {
			if found, ok := secretPath(path+"."+key, typed[key]); ok {
				return found, true
			}
		}
	case []any:
		for index, item := range typed {
			if found, ok := secretPath(fmt.Sprintf("%s[%d]", path, index), item); ok {
				return found, true
			}
		}
	}
	return "", false
}

func secretKey(key string) bool {
	var compact strings.Builder
	compact.Grow(len(key))
	for _, char := range key {
		if char == '_' || char == '-' || char == '.' || char == ' ' {
			continue
		}
		compact.WriteRune(unicode.ToLower(char))
	}
	normalized := compact.String()
	for _, term := range secretTerms {
		if strings.Contains(normalized, term) {
			return true
		}
	}
	return false
}

func nullText(value string) any {
	if value == "" {
		return nil
	}
	return value
}
