package effect_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

func TestTheRunCommandKindIsOneKindOfItsOwn(t *testing.T) {
	if got := effect.KindName(effect.KindRunCommand); got != "run_command" {
		t.Fatalf("kind name = %q, want run_command", got)
	}
	if verb, runs := effect.SystemctlVerb(effect.KindRunCommand); runs {
		t.Fatalf("the run kind carries the systemctl verb %q, want none", verb)
	}
}

func TestACompletedCommandIsItsOwnProbeAndStateWord(t *testing.T) {
	if !effect.ProbeKnown(effect.ProbeCommandCompleted) {
		t.Fatal("the command probe is outside the vocabulary")
	}
	if !effect.Satisfies(effect.ProbeCommandCompleted, effect.StateCompleted, effect.StateCompleted) {
		t.Fatal("a completed command did not satisfy its own declaration")
	}
	if !effect.ProbeSatisfied(effect.ProbeCommandCompleted, effect.StateCompleted) {
		t.Fatal("the completed state was not a measured reading")
	}
	if effect.Satisfies(effect.ProbeCommandCompleted, effect.StateActive, effect.StateActive) {
		t.Fatal("the command probe accepted the unit vocabulary")
	}
	if effect.Satisfies(effect.ProbeUnitActive, effect.StateCompleted, effect.StateCompleted) {
		t.Fatal("the unit probe accepted the command vocabulary")
	}
	if _, derived := effect.Kind(effect.ProbeCommandCompleted, effect.StateCompleted); derived {
		t.Fatal("the command probe derived an effect from a unit")
	}
}
