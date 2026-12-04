package recovery_test

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/recovery"
)

func TestReconcileListsUnresolvedIntentsAndStaleOwnershipOldestFirst(t *testing.T) {
	w := newWorld(t)
	generated := nowUTC().Add(-time.Hour)
	early := generated.Add(-3 * time.Hour)
	late := generated.Add(-time.Hour)

	holder := "agent-late"
	pkg := w.packageOf(t)
	pkg.Operations = recovery.Operations{
		GeneratedAt: generated,
		Unresolved: []recovery.UnresolvedIntent{
			{OperationID: "op-3", IntentID: "intent-late", TargetRef: "svc/host-a/0", State: "unresolved", Holder: &holder, LeaseExpiresAt: &late},
			{OperationID: "op-1", IntentID: "intent-early", TargetRef: "svc/host-b/0", State: "unresolved", Holder: &holder, LeaseExpiresAt: &early},
			{OperationID: "op-2", IntentID: "intent-nolease", TargetRef: "svc/host-c/0", State: "cancelling"},
		},
		StaleOwnership: []recovery.StaleOwnership{
			{IntentID: "intent-late", Holder: "agent-late", LeaseExpiresAt: late},
			{IntentID: "intent-early", Holder: "agent-early", LeaseExpiresAt: early},
		},
	}
	path := w.sealedPackage(t, pkg)

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the package: %v", err)
	}

	result, err := recovery.Reconcile(recovery.ReconcileOptions{
		PackagePath:        path,
		RecoveryPassphrase: recoveryPassphrase,
		Now:                generated.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	if got := intentIDs(result.Unresolved); !equalStrings(got, []string{"intent-early", "intent-late", "intent-nolease"}) {
		t.Fatalf("unresolved order = %v, want the oldest lease first", got)
	}
	if got := staleIDs(result.StaleOwnership); !equalStrings(got, []string{"intent-early", "intent-late"}) {
		t.Fatalf("stale ownership order = %v, want the oldest lease first", got)
	}
	if result.Unresolved[1].Holder == nil || *result.Unresolved[1].Holder != "agent-late" {
		t.Fatalf("unresolved row = %+v, want its holder", result.Unresolved[1])
	}
	if result.Unresolved[2].Holder != nil || result.Unresolved[2].LeaseExpiresAt != nil {
		t.Fatalf("unresolved row = %+v, want no holder and no lease", result.Unresolved[2])
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the package again: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("reconcile rewrote the package")
	}
}

func TestReconcileRefusesMaterialItCannotTrust(t *testing.T) {
	w := newWorld(t)
	stale := w.packageOf(t)
	stale.Operations = recovery.Operations{GeneratedAt: nowUTC().Add(-recovery.MaxOperationsAge - time.Minute)}

	empty := w.packageOf(t)
	empty.Operations = recovery.Operations{}

	cases := []struct {
		name string
		path string
		want error
	}{
		{name: "absent package", path: "", want: recovery.ErrNotFound},
		{name: "stale operations export", path: w.sealedPackage(t, stale), want: recovery.ErrOperationsStale},
		{name: "no operations export", path: w.sealedPackage(t, empty), want: recovery.ErrOperations},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			path := testCase.path
			if path == "" {
				path = w.dir + "/absent.age"
			}
			_, err := recovery.Reconcile(recovery.ReconcileOptions{
				PackagePath:        path,
				RecoveryPassphrase: recoveryPassphrase,
			})
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func intentIDs(intents []recovery.UnresolvedIntent) []string {
	ids := make([]string, 0, len(intents))
	for _, intent := range intents {
		ids = append(ids, intent.IntentID)
	}
	return ids
}

func staleIDs(stale []recovery.StaleOwnership) []string {
	ids := make([]string, 0, len(stale))
	for _, row := range stale {
		ids = append(ids, row.IntentID)
	}
	return ids
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
