package seama_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/bootstrap"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
)

func TestTheAbsentManagerAccountIsOneRefusalCode(t *testing.T) {
	const code = "manager_account_absent"

	for name, emitted := range map[string]string{
		"bootstrap": bootstrap.ReasonManagerAccountAbsent,
		"roleprep":  roleprep.ReasonManagerAccountAbsent,
		"component": component.ReasonManagerAccountAbsent,
	} {
		if emitted != code {
			t.Fatalf("%s emits %q, want the stable refusal code %q", name, emitted, code)
		}
	}
}
