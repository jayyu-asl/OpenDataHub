package effect_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func TestABootstrapProbeProvesTheDeclaredHostState(t *testing.T) {
	cases := []struct {
		probe    string
		desired  string
		observed string
		want     bool
	}{
		{probe: effect.ProbeAccountPresent, desired: effect.StatePresent, observed: effect.StatePresent, want: true},
		{probe: effect.ProbeAccountPresent, desired: effect.StatePresent, observed: effect.StateAbsent, want: false},
		{probe: effect.ProbePathPresent, desired: effect.StatePresent, observed: effect.StatePresent, want: true},
		{probe: effect.ProbePathPresent, desired: effect.StatePresent, observed: effect.StateAbsent, want: false},
		{probe: effect.ProbePathPresent, desired: effect.StateAbsent, observed: effect.StateAbsent, want: true},
		{probe: effect.ProbeAgentEnrolled, desired: effect.StateEnrolled, observed: effect.StateEnrolled, want: true},
		{probe: effect.ProbeAgentEnrolled, desired: effect.StateEnrolled, observed: effect.StatePending, want: false},
		{probe: effect.ProbeAgentEnrolled, desired: effect.StateEnrolled, observed: effect.StateActive, want: false},
	}
	for _, tc := range cases {
		if !effect.ProbeKnown(tc.probe) {
			t.Fatalf("%s is not a known probe", tc.probe)
		}
		if got := effect.Satisfies(tc.probe, tc.desired, tc.observed); got != tc.want {
			t.Fatalf("Satisfies(%s, %s, %s) = %v, want %v", tc.probe, tc.desired, tc.observed, got, tc.want)
		}
	}
}

func TestABootstrapProbeNeverDerivesAnEffectForAnAgent(t *testing.T) {
	manifest, err := rolemanifest.Load("../../contracts/roles/starter-set.json", "../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}
	derivation := privilege.NewDerivation(manifest)

	probes := []string{effect.ProbeAccountPresent, effect.ProbePathPresent, effect.ProbeAgentEnrolled}
	for _, probe := range probes {
		for _, desired := range []string{effect.StatePresent, effect.StateAbsent, effect.StateEnrolled, "running", "stopped"} {
			for _, probeOnly := range []bool{false, true} {
				if derived, ok := derivation.Effect(probe, desired, "agent", "bootstrap", probeOnly); ok {
					t.Fatalf("%s/%s derived the effect %s for an Agent", probe, desired, effect.KindName(derived.Kind))
				}
			}
		}
	}
}

func TestABootstrapStateIsMeasuredForACancelledIntent(t *testing.T) {
	if !effect.ObservedNotApplied(effect.ProbeAccountPresent, effect.StatePresent, effect.StateAbsent) {
		t.Fatal("an absent account does not prove the effect is not in place")
	}
	if effect.ObservedNotApplied(effect.ProbeAccountPresent, effect.StatePresent, effect.StatePresent) {
		t.Fatal("a present account proved the effect absent")
	}
	if effect.ObservedNotApplied(effect.ProbePathPresent, effect.StatePresent, "unknown") {
		t.Fatal("an unmeasured state proved the effect absent")
	}
}
