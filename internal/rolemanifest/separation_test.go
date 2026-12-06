package rolemanifest_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func TestTheDeclaredRootsKeepPayloadUnitsAndDirectoriesApart(t *testing.T) {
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
		rule   string
	}{
		{
			name: "configuration directories inside the payload root",
			mutate: func(t *testing.T, document map[string]any) {
				document["roots"].(map[string]any)["config"] = "/opt/odh/bundles/{artifact}/{role}/conf"
			},
			rule: rolemanifest.RuleRootNesting,
		},
		{
			name: "log directories inside the units root",
			mutate: func(t *testing.T, document map[string]any) {
				document["roots"].(map[string]any)["log"] = "/etc/systemd/system/{account}"
			},
			rule: rolemanifest.RuleRootNesting,
		},
		{
			name: "a configuration template that names no role",
			mutate: func(t *testing.T, document map[string]any) {
				document["roots"].(map[string]any)["config"] = "/etc/{artifact}/conf"
			},
			rule: rolemanifest.RuleDuplicate,
		},
		{
			name: "a template that renders a path carrying a placeholder",
			mutate: func(t *testing.T, document map[string]any) {
				document["roots"].(map[string]any)["log"] = "/var/log/{cluster}"
			},
			rule: rolemanifest.RuleSchema,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			document := starterSet(t)
			tc.mutate(t, document)
			_, err := parse(t, document)
			requireRefusal(t, err, tc.rule)
		})
	}
}
