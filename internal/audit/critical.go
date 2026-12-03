package audit

import (
	"context"
	"database/sql"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

func Critical(ctx context.Context, db *store.DB, event Event, effect func(context.Context, *sql.Tx) error) error {
	return db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := effect(ctx, tx); err != nil {
			return err
		}
		return Append(ctx, tx, db.Engine(), event)
	})
}
