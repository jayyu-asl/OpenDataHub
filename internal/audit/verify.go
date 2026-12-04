package audit

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

func Verify(ctx context.Context, db *store.DB) (Result, error) {
	rows, err := db.SQL().QueryContext(ctx, "SELECT audit_id, occurred_at, actor, action, object_type, object_id, prev_state, new_state, controller_epoch, detail, prev_hash, row_hash FROM management_audit ORDER BY audit_id")
	if err != nil {
		return Result{}, fmt.Errorf("audit: cannot read the chain: %w", err)
	}
	defer func() { _ = rows.Close() }()

	result := Result{Valid: true}
	previous := ""
	for rows.Next() {
		var identifier int64
		var occurredAt time.Time
		var actor, action, objectType, objectID, rowHash string
		var controllerEpoch int64
		var prevState, newState, detail, prevHash sql.NullString

		if err := rows.Scan(&identifier, &occurredAt, &actor, &action, &objectType, &objectID, &prevState, &newState, &controllerEpoch, &detail, &prevHash, &rowHash); err != nil {
			return Result{}, fmt.Errorf("audit: cannot read a chain row: %w", err)
		}

		result.Entries++
		record := func(code string) {
			if result.FirstGap == nil {
				result.FirstGap = &Gap{Position: identifier, Code: code}
				result.Valid = false
			}
		}

		if !prevHash.Valid || prevHash.String != previous {
			record(CodePrevHashMismatch)
		}

		row := chainRow{
			OccurredAt:      occurredAt.UTC(),
			Actor:           actor,
			Action:          action,
			ObjectType:      objectType,
			ObjectID:        objectID,
			PrevState:       prevState.String,
			NewState:        newState.String,
			ControllerEpoch: controllerEpoch,
			Detail:          detailText(detail),
			PrevHash:        prevHash.String,
		}
		if row.hash() != rowHash {
			record(CodeRowHashMismatch)
		}
		previous = rowHash
	}
	if err := rows.Err(); err != nil {
		return Result{}, fmt.Errorf("audit: cannot read the chain: %w", err)
	}
	return result, nil
}

func detailText(detail sql.NullString) string {
	if !detail.Valid {
		return "null"
	}
	return detail.String
}
