package distribution

import (
	"context"
	"database/sql"
	"errors"
	"strings"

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
	manifest, err := verifiedManifest(verification)
	if err == nil {
		err = manifest.Verify(verification.Media)
	}
	if err == nil {
		return manifest, nil
	}
	if recordErr := recordRefusal(ctx, db, attribution, verification, err, ""); recordErr != nil {
		return Manifest{}, recordErr
	}
	return Manifest{}, err
}

func VerifyDocumentsRecorded(ctx context.Context, db *store.DB, attribution Attribution, verification Verification, documents []PlacedDocument) error {
	return verifyRecorded(ctx, db, attribution, verification, subjectOf(documents), func(manifest Manifest) error {
		return manifest.VerifyDocuments(documents)
	})
}

func VerifyRuntimeRecorded(ctx context.Context, db *store.DB, attribution Attribution, verification Verification, bundleID string, entries []Entry, observed []Observed) error {
	return verifyRecorded(ctx, db, attribution, verification, bundleID, func(manifest Manifest) error {
		return manifest.VerifyRuntime(bundleID, entries, observed)
	})
}

func VerifyPlacedRecorded(ctx context.Context, db *store.DB, attribution Attribution, verification Verification, bundleID string, entries []Entry, observed []Observed) error {
	return verifyRecorded(ctx, db, attribution, verification, bundleID, func(manifest Manifest) error {
		return manifest.VerifyPlaced(bundleID, entries, observed)
	})
}

func VerifyPayloadRecorded(ctx context.Context, db *store.DB, attribution Attribution, verification Verification, bundleID string, entries []Entry) error {
	return verifyRecorded(ctx, db, attribution, verification, bundleID, func(manifest Manifest) error {
		return manifest.VerifyPayload(bundleID, entries)
	})
}

func subjectOf(documents []PlacedDocument) string {
	identifiers := make([]string, 0, len(documents))
	for _, document := range documents {
		identifiers = append(identifiers, document.ID)
	}
	return strings.Join(identifiers, ",")
}

func verifyRecorded(ctx context.Context, db *store.DB, attribution Attribution, verification Verification, subject string, verify func(Manifest) error) error {
	manifest, err := verifiedManifest(verification)
	if err == nil {
		err = verify(manifest)
	}
	if err == nil {
		return nil
	}
	if recordErr := recordRefusal(ctx, db, attribution, verification, err, subject); recordErr != nil {
		return recordErr
	}
	return err
}

func verifiedManifest(verification Verification) (Manifest, error) {
	return Verified(verification.Source, verification.SchemaSource, verification.Signature, verification.Trust)
}

func recordRefusal(ctx context.Context, db *store.DB, attribution Attribution, verification Verification, err error, subject string) error {
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		return nil
	}
	return record(ctx, db, attribution, verification, refusal, subject)
}

func record(ctx context.Context, db *store.DB, attribution Attribution, verification Verification, refusal *Refusal, subject string) error {
	detail := map[string]any{
		"code":           refusal.Code,
		"reason":         refusal.Detail,
		"media_revision": verification.Media.Revision,
		"claim":          verification.Media.Claim,
	}
	if subject != "" {
		detail["subject"] = subject
	}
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
		Detail:          detail,
	}
	return db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return audit.Append(ctx, tx, db.Engine(), event)
	})
}
