package handoff

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

func TestAPolicyRefusalThatAttemptedNothingSaysSo(t *testing.T) {
	refusal := refusalOf("namenode/node-a/nn1", effect.RefusalPolicyRefused, "unit_start", "", "")
	if refusal.Command != NoCommandAttempted || refusal.MissingList != NoListMissing {
		t.Fatalf("an operation-only policy refusal = %+v, want it to say that nothing was attempted", refusal)
	}

	attempted := refusalOf("namenode/node-a/nn1", effect.RefusalPolicyRefused, "unit_start", "/usr/bin/systemctl start odh-namenode-nn1.service", "odh-agent")
	if attempted.Command != "/usr/bin/systemctl start odh-namenode-nn1.service" || attempted.MissingList != "odh-agent" {
		t.Fatalf("a policy refusal that attempted a command = %+v", attempted)
	}
}
