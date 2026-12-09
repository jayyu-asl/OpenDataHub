package rolemanifest_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func TestTheStarterSetDeclaresTheBootstrapInstallation(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	if manifest.Accounts[rolemanifest.Manager].Group != "odh-manager" || manifest.Accounts[rolemanifest.Manager].Home != "/var/lib/odh-manager" {
		t.Fatalf("the manager's account = %+v, want the odh-manager group and home", manifest.Accounts[rolemanifest.Manager])
	}
	if manifest.Accounts[rolemanifest.Agent].Group != "odh-agent" || manifest.Accounts[rolemanifest.Agent].Home != "/var/lib/odh-agent" {
		t.Fatalf("the agent's account = %+v, want the odh-agent group and home", manifest.Accounts[rolemanifest.Agent])
	}

	bootstrap := manifest.Bootstrap
	if bootstrap.Staging.Path != "/var/lib/odh-manager/bootstrap" || bootstrap.Staging.Account != rolemanifest.Manager {
		t.Fatalf("staging = %+v, want the staging directory inside the manager's own home", bootstrap.Staging)
	}
	if len(bootstrap.Directories) != 1 {
		t.Fatalf("directories = %+v, want the agent's home that holds the placed token", bootstrap.Directories)
	}
	if bootstrap.Directories[0].Path != "/var/lib/odh-agent" || bootstrap.Directories[0].Account != rolemanifest.Agent {
		t.Fatalf("directories = %+v, want /var/lib/odh-agent owned by the agent", bootstrap.Directories)
	}
	if len(bootstrap.Placements) != 5 {
		t.Fatalf("placements = %+v, want the configuration, trust anchor, manifest, schema and token", bootstrap.Placements)
	}

	agent := bootstrap.Agent
	if agent.Package != "odh-agent" || agent.EnrollmentUnit != "odh-agent-enroll.service" {
		t.Fatalf("agent = %+v, want the odh-agent package and its enrollment unit", agent)
	}
	if agent.StateDirectory != "/var/lib/odh-agent" {
		t.Fatalf("agent state directory = %q", agent.StateDirectory)
	}
	for name, want := range map[string]string{
		"agent.yaml":                "/etc/odh-agent/conf/odh-agent.yaml",
		"ca.pem":                    "/etc/odh-agent/ca/ca.pem",
		"role-manifest.json":        "/etc/odh-agent/conf/role-manifest.json",
		"role-manifest.schema.json": "/etc/odh-agent/conf/role-manifest.schema.json",
		"enrollment-token":          "/var/lib/odh-agent/enrollment-token",
	} {
		found := false
		for _, placement := range bootstrap.Placements {
			if placement.Name == name && placement.Destination == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("the placement %s does not land at %s: %+v", name, want, bootstrap.Placements)
		}
	}

	instance, found := manifest.AccountRole(rolemanifest.Agent)
	if !found || instance.Unit != "odh-agent.service" {
		t.Fatalf("the agent's role = %+v (found %v), want the odh-agent management unit", instance, found)
	}
	if _, found := manifest.AccountRole(rolemanifest.Manager); !found {
		t.Fatal("the manager carries no management role")
	}
}

func TestABootstrapDirectoryOutsideTheDeclaredPathsIsRefused(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, document map[string]any)
		rule   string
	}{
		{
			name: "a directory that is not the home of the account that would own it",
			mutate: func(t *testing.T, document map[string]any) {
				bootstrapOf(document)["directories"].([]any)[0].(map[string]any)["path"] = "/var/lib/odh/agent"
			},
			rule: rolemanifest.RuleBootstrapPath,
		},
		{
			name: "a directory outside the home of the account that would own it",
			mutate: func(t *testing.T, document map[string]any) {
				bootstrapOf(document)["staging"].(map[string]any)["path"] = "/var/lib/odh-agent/bootstrap"
			},
			rule: rolemanifest.RuleBootstrapPath,
		},
		{
			name: "a placement the agent does not declare",
			mutate: func(t *testing.T, document map[string]any) {
				bootstrapOf(document)["agent"].(map[string]any)["enrollment_token"] = "nowhere"
			},
			rule: rolemanifest.RuleBootstrapPlacement,
		},
		{
			name: "a placement destination outside the declared directories",
			mutate: func(t *testing.T, document map[string]any) {
				placementsOf(document)[0].(map[string]any)["destination"] = "/etc/odh-elsewhere/agent.yaml"
			},
			rule: rolemanifest.RuleBootstrapPath,
		},
		{
			name: "a placement source outside the staging directory",
			mutate: func(t *testing.T, document map[string]any) {
				placementsOf(document)[0].(map[string]any)["name"] = "../agent.yaml"
			},
			rule: rolemanifest.RuleSchema,
		},
		{
			name: "a package the agent role does not declare",
			mutate: func(t *testing.T, document map[string]any) {
				bootstrapOf(document)["agent"].(map[string]any)["package"] = "odh-manager"
			},
			rule: rolemanifest.RuleUnknownArtifact,
		},
		{
			name: "a state directory the agent does not own",
			mutate: func(t *testing.T, document map[string]any) {
				bootstrapOf(document)["agent"].(map[string]any)["state_directory"] = "/etc/odh-agent/conf"
			},
			rule: rolemanifest.RuleBootstrapPath,
		},
		{
			name: "a mode that is not four octal digits",
			mutate: func(t *testing.T, document map[string]any) {
				bootstrapOf(document)["staging"].(map[string]any)["mode"] = "rwx"
			},
			rule: rolemanifest.RuleSchema,
		},
		{
			name: "a duplicate placement name",
			mutate: func(t *testing.T, document map[string]any) {
				placements := placementsOf(document)
				placements[1].(map[string]any)["name"] = placements[0].(map[string]any)["name"]
			},
			rule: rolemanifest.RuleDuplicate,
		},
		{
			name: "a bootstrap account that is neither the manager nor the agent",
			mutate: func(t *testing.T, document map[string]any) {
				bootstrapOf(document)["staging"].(map[string]any)["account"] = "c"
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

func TestAnAccountHomeOutsideTheDeclaredHomeRootIsRefused(t *testing.T) {
	document := starterSet(t)
	document["accounts"].(map[string]any)["agent"].(map[string]any)["home"] = "/home/odh-agent"

	_, err := parse(t, document)
	requireRefusal(t, err, rolemanifest.RuleAccountHome)
}

func bootstrapOf(document map[string]any) map[string]any {
	return document["bootstrap"].(map[string]any)
}

func placementsOf(document map[string]any) []any {
	return bootstrapOf(document)["placements"].([]any)
}
