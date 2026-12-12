package acceptance

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestOneRunHoldsTheLeaseOfAGuestAtATime(t *testing.T) {
	lease := NewLease(t.TempDir(), "guest-a.example.test")
	lease.Poll = 10 * time.Millisecond

	release, err := lease.Acquire(context.Background())
	if err != nil {
		t.Fatalf("take the lease: %v", err)
	}

	waiting := make(chan error, 1)
	go func() {
		release, err := lease.Acquire(context.Background())
		if err == nil {
			release()
		}
		waiting <- err
	}()

	select {
	case err := <-waiting:
		t.Fatalf("the second run took the lease of the same guest while it was held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	release()

	select {
	case err := <-waiting:
		if err != nil {
			t.Fatalf("the second run could not take the released lease: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second run never took the released lease")
	}
}

func TestALeaseWaitsOnlyAsLongAsItsContext(t *testing.T) {
	lease := NewLease(t.TempDir(), "guest-b.example.test")
	lease.Poll = 10 * time.Millisecond

	release, err := lease.Acquire(context.Background())
	if err != nil {
		t.Fatalf("take the lease: %v", err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := lease.Acquire(ctx); err == nil {
		t.Fatal("the waiting run took a lease another run held")
	}
}

func TestALeaseIsNamedAfterItsGuest(t *testing.T) {
	lease := NewLease(t.TempDir(), "Guest-A.example.test")
	if name := filepath.Base(lease.Path()); name != "lease-guest-a.example.test" {
		t.Fatalf("the lease of the guest = %q, want it named after the guest", name)
	}
}

func TestALeaseNamesItsHost(t *testing.T) {
	if _, err := NewLease(t.TempDir(), "").Acquire(context.Background()); err == nil {
		t.Fatal("a lease with no host was taken")
	}
}
