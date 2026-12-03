package recovery

import (
	"fmt"
	"sort"
	"time"
)

type ReconcileOptions struct {
	PackagePath        string
	RecoveryPassphrase string
	Now                time.Time
}

type ReconcileResult struct {
	GeneratedAt    time.Time
	Unresolved     []UnresolvedIntent
	StaleOwnership []StaleOwnership
}

func Reconcile(opts ReconcileOptions) (ReconcileResult, error) {
	pkg, err := Open(opts.PackagePath, opts.RecoveryPassphrase)
	if err != nil {
		return ReconcileResult{}, err
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if pkg.Operations.GeneratedAt.IsZero() {
		return ReconcileResult{}, fmt.Errorf("%w: the package records no generated_at", ErrOperations)
	}
	if age := now.UTC().Sub(pkg.Operations.GeneratedAt); age > MaxOperationsAge {
		return ReconcileResult{}, fmt.Errorf("%w: the operations export was generated %s ago, the limit is %s",
			ErrOperationsStale, age.Truncate(time.Second), MaxOperationsAge)
	}

	return ReconcileResult{
		GeneratedAt:    pkg.Operations.GeneratedAt.UTC(),
		Unresolved:     oldestIntentFirst(pkg.Operations.Unresolved),
		StaleOwnership: oldestLeaseFirst(pkg.Operations.StaleOwnership),
	}, nil
}

func oldestIntentFirst(intents []UnresolvedIntent) []UnresolvedIntent {
	ordered := make([]UnresolvedIntent, len(intents))
	copy(ordered, intents)
	sort.SliceStable(ordered, func(left, right int) bool {
		leftLease, rightLease := ordered[left].LeaseExpiresAt, ordered[right].LeaseExpiresAt
		switch {
		case leftLease == nil && rightLease == nil:
		case leftLease == nil:
			return false
		case rightLease == nil:
			return true
		case !leftLease.Equal(*rightLease):
			return leftLease.Before(*rightLease)
		}
		return ordered[left].IntentID < ordered[right].IntentID
	})
	return ordered
}

func oldestLeaseFirst(stale []StaleOwnership) []StaleOwnership {
	ordered := make([]StaleOwnership, len(stale))
	copy(ordered, stale)
	sort.SliceStable(ordered, func(left, right int) bool {
		if !ordered[left].LeaseExpiresAt.Equal(ordered[right].LeaseExpiresAt) {
			return ordered[left].LeaseExpiresAt.Before(ordered[right].LeaseExpiresAt)
		}
		return ordered[left].IntentID < ordered[right].IntentID
	})
	return ordered
}
