package distribution

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	ActionVerificationRefused = "distribution_verification_refused"

	objectTypeMedia = "distribution_media"
	stateRefused    = "refused"
)

type Attribution struct {
	Actor           string
	Effective       string
	Scope           string
	CorrelationID   string
	ControllerEpoch int64
}

type Verification struct {
	Distribution string
	Source       []byte
	SchemaSource []byte
	Signature    Signature
	Trust        Trust
	Media        Media
}

func VerifyRecorded(ctx context.Context, db *store.DB, attribution Attribution, verification Verification) (Manifest, error) {
	manifest, err := verify(verification)
	if err == nil {
		return manifest, nil
	}

	var refusal *Refusal
	if !errors.As(err, &refusal) {
		return Manifest{}, err
	}
	if recordErr := record(ctx, db, attribution, verification, refusal); recordErr != nil {
		return Manifest{}, recordErr
	}
	return Manifest{}, err
}

func verify(verification Verification) (Manifest, error) {
	manifest, err := Verified(verification.Source, verification.SchemaSource, verification.Signature, verification.Trust)
	if err != nil {
		return Manifest{}, err
	}
	if err := manifest.Verify(verification.Media); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func record(ctx context.Context, db *store.DB, attribution Attribution, verification Verification, refusal *Refusal) error {
	event := audit.Event{
		Actor:           attribution.Actor,
		Effective:       attribution.Effective,
		Scope:           attribution.Scope,
		Action:          ActionVerificationRefused,
		ObjectType:      objectTypeMedia,
		ObjectID:        verification.Distribution,
		NewState:        stateRefused,
		ControllerEpoch: attribution.ControllerEpoch,
		CorrelationID:   attribution.CorrelationID,
		Detail: map[string]any{
			"code":           refusal.Code,
			"reason":         refusal.Detail,
			"media_revision": verification.Media.Revision,
			"claim":          verification.Media.Claim,
		},
	}
	return db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return audit.Append(ctx, tx, db.Engine(), event)
	})
}
