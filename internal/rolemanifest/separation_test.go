package rolemanifest_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func TestTheDeclaredRootsKeepPayloadConfigurationStateAndLogsApart(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}
	if err := manifest.Separation(); err != nil {
		t.Fatalf("the declared roots are not separate: %v", err)
	}
}

func TestARootThatLiesInsideAnotherIsRefused(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, document map[string]any)
	}{
		{
			name: "state inside the payload root",
			mutate: func(t *testing.T, document map[string]any) {
				document["roots"].(map[string]any)["state"] = "/opt/odh/bundles/state"
			},
		},
		{
			name: "local logs inside the persistent state root",
			mutate: func(t *testing.T, document map[string]any) {
				document["roots"].(map[string]any)["log"] = "/var/lib/odh/roles/log"
			},
		},
		{
			name: "role configuration inside the payload root",
			mutate: func(t *testing.T, document map[string]any) {
				document["roots"].(map[string]any)["config"] = "/opt/odh/bundles/conf"
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			document := starterSet(t)
			tc.mutate(t, document)
			_, err := parse(t, document)
			requireRefusal(t, err, rolemanifest.RuleRootNesting)
		})
	}
}
