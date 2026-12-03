package pki_test

import (
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/pki"
)

var issueTime = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

func TestTheConstantSetFixesTheLifecycleBounds(t *testing.T) {
	if pki.LeafLifetime != 30*24*time.Hour {
		t.Fatalf("leaf lifetime = %v, want 30 days", pki.LeafLifetime)
	}
	if pki.WarningWindow != 7*24*time.Hour {
		t.Fatalf("warning window = %v, want 7 days", pki.WarningWindow)
	}

	notAfter := issueTime.Add(pki.LeafLifetime)
	if got, want := pki.RenewalDueAt(issueTime, notAfter), issueTime.Add(20*24*time.Hour); !got.Equal(want) {
		t.Fatalf("renewal point = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
	if got, want := pki.WarningAt(notAfter), issueTime.Add(23*24*time.Hour); !got.Equal(want) {
		t.Fatalf("warning point = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestTheLifecycleStatesAtTheirBoundaries(t *testing.T) {
	notBefore := issueTime
	notAfter := issueTime.Add(pki.LeafLifetime)
	renewal := issueTime.Add(20 * 24 * time.Hour)
	warning := issueTime.Add(23 * 24 * time.Hour)

	cases := []struct {
		name string
		now  time.Time
		want string
	}{
		{name: "before the leaf is valid", now: notBefore.Add(-time.Minute), want: pki.StateOK},
		{name: "at issue", now: notBefore, want: pki.StateOK},
		{name: "one nanosecond before the renewal point", now: renewal.Add(-time.Nanosecond), want: pki.StateOK},
		{name: "at the renewal point", now: renewal, want: pki.StateRenewalDue},
		{name: "one nanosecond before the warning point", now: warning.Add(-time.Nanosecond), want: pki.StateRenewalDue},
		{name: "at the warning point", now: warning, want: pki.StateWarning},
		{name: "one nanosecond before expiry", now: notAfter.Add(-time.Nanosecond), want: pki.StateWarning},
		{name: "at expiry", now: notAfter, want: pki.StateExpired},
		{name: "after expiry", now: notAfter.Add(time.Hour), want: pki.StateExpired},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := pki.State(tc.now, notBefore, notAfter); got != tc.want {
				t.Fatalf("state at %s = %q, want %q", tc.now.Format(time.RFC3339Nano), got, tc.want)
			}
		})
	}
}

func TestTheRenewalPointFollowsTheLeafLifetime(t *testing.T) {
	notBefore := issueTime
	notAfter := issueTime.Add(24 * time.Hour)

	if got, want := pki.RenewalDueAt(notBefore, notAfter), issueTime.Add(16*time.Hour); !got.Equal(want) {
		t.Fatalf("renewal point = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
	if pki.RenewalDue(issueTime.Add(16*time.Hour-time.Nanosecond), notBefore, notAfter) {
		t.Fatal("a leaf before two-thirds of its lifetime is due for renewal")
	}
	if !pki.RenewalDue(issueTime.Add(16*time.Hour), notBefore, notAfter) {
		t.Fatal("a leaf at two-thirds of its lifetime is not due for renewal")
	}
}
