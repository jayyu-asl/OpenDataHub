package operation

import "testing"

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
