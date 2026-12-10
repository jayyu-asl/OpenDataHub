package operation

import (
	"strings"
	"testing"
)

func TestAPlanCarriesTheEffectivePrivilegesReadAsItsOwnTarget(t *testing.T) {
	plan := Plan{Steps: []Step{{
		Name: "read-effective-privileges",
		Targets: []Target{{
			Ref:          "privilege-preflight/node-a.example.test/listing",
			DesiredState: "listed",
			Probe:        ProbeEffectivePrivileges,
			EffectClass:  EffectObserveFirst,
		}},
	}}}
	if err := plan.Validate(); err != nil {
		t.Fatalf("the effective privileges read was refused: %v", err)
	}
}

func TestTheEffectivePrivilegesReadNamesNoRoleAndNoInstance(t *testing.T) {
	refused := map[string]Target{
		"a role instance": {
			Ref:          "namenode/node-a.example.test/nn1",
			DesiredState: "listed",
			Probe:        ProbeEffectivePrivileges,
			EffectClass:  EffectObserveFirst,
		},
		"another desired state": {
			Ref:          "privilege-preflight/node-a.example.test/listing",
			DesiredState: "running",
			Probe:        ProbeEffectivePrivileges,
			EffectClass:  EffectObserveFirst,
		},
	}
	for name, target := range refused {
		plan := Plan{Steps: []Step{{Name: "read", Targets: []Target{target}}}}
		if err := plan.Validate(); err == nil {
			t.Fatalf("a target carrying %s was admitted", name)
		}
	}
}

func TestAPlanCarriesTheReviewedCommandAnEntryPins(t *testing.T) {
	command := []string{"/usr/bin/dnf", "-y", "--disablerepo=*", "--enablerepo=odh-offline", "install", "hadoop"}
	plan := Plan{Steps: []Step{{
		Name: "run-command",
		Targets: []Target{{
			Ref:          "agent_command/" + command[5] + "/8f5f2f0d3d3f7a11",
			DesiredState: StateCompleted,
			Probe:        ProbeCommandCompleted,
			EffectClass:  EffectNonRetryable,
			Command:      command,
		}},
	}}}
	if err := plan.Validate(); err != nil {
		t.Fatalf("the command the entry pins was refused: %v", err)
	}
}

func TestAPlanRefusesACommandVectorThatIsNotStructural(t *testing.T) {
	sixtyFive := make([]string, 65)
	for index := range sixtyFive {
		sixtyFive[index] = "argument"
	}
	refused := map[string][]string{
		"an empty argument":  {"/usr/bin/cat", ""},
		"sixty-five entries": sixtyFive,
		"an oversized one":   {"/usr/bin/cat", strings.Repeat("a", maxCommandArgument+1)},
	}
	for name, command := range refused {
		plan := Plan{Steps: []Step{{
			Name: "run-command",
			Targets: []Target{{
				Ref:          "agent_command/node-a/8f5f2f0d3d3f7a11",
				DesiredState: StateCompleted,
				Probe:        ProbeCommandCompleted,
				EffectClass:  EffectNonRetryable,
				Command:      command,
			}},
		}}}
		if err := plan.Validate(); err == nil {
			t.Fatalf("a command vector carrying %s was admitted", name)
		}
	}
}
