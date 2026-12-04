package privilege_test

import (
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func requireRefusal(t *testing.T, err error, rule string) {
	t.Helper()

	if err == nil {
		t.Fatalf("the generator accepted a shape that must be refused by %s", rule)
	}
	var refusal *privilege.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("the refusal is not a privilege.Refusal: %v", err)
	}
	if refusal.Rule != rule {
		t.Fatalf("refusal rule = %q, want %q: %v", refusal.Rule, rule, err)
	}
}

func familyNamed(t *testing.T, manifest *rolemanifest.Manifest, name string) *rolemanifest.Family {
	t.Helper()

	for index := range manifest.Families {
		if manifest.Families[index].Family == name {
			return &manifest.Families[index]
		}
	}
	t.Fatalf("the starter set declares no family %s", name)
	return nil
}

func roleNamed(t *testing.T, family *rolemanifest.Family, name string) *rolemanifest.Role {
	t.Helper()

	for index := range family.Roles {
		if family.Roles[index].Role == name {
			return &family.Roles[index]
		}
	}
	t.Fatalf("the family %s declares no role %s", family.Family, name)
	return nil
}

func actionNamed(t *testing.T, manifest *rolemanifest.Manifest, id string) *rolemanifest.NativeAction {
	t.Helper()

	for index := range manifest.NativeActions {
		if manifest.NativeActions[index].ID == id {
			return &manifest.NativeActions[index]
		}
	}
	t.Fatalf("the starter set declares no native action %s", id)
	return nil
}

func TestTheGeneratorRefusesAShapeThatWouldWidenTheLists(t *testing.T) {
	cases := []struct {
		name    string
		shape   func(t *testing.T, manifest *rolemanifest.Manifest)
		resolve privilege.Resolver
		rule    string
	}{
		{
			name: "a wildcard in a destination root",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				manifest.Roots.Units = "/etc/systemd/system*"
			},
			rule: privilege.RuleForbiddenDestination,
		},
		{
			name: "a destination root that is not an absolute path",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				manifest.Roots.Units = "etc/systemd/system"
			},
			rule: privilege.RuleForbiddenDestination,
		},
		{
			name: "a wildcarded offline repository",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				manifest.OfflineRepository = "odh-offline*"
			},
			rule: privilege.RuleForbiddenArgument,
		},
		{
			name: "a caller-chosen bundle identity",
			resolve: func(string) (privilege.Bundle, error) {
				return privilege.Bundle{Identity: "hadoop-3.5.0/../../etc", PayloadRoot: "/opt/odh/bundles"}, nil
			},
			rule: privilege.RuleForbiddenBundle,
		},
		{
			name: "a caller-chosen payload root",
			resolve: func(string) (privilege.Bundle, error) {
				return privilege.Bundle{Identity: "hadoop-3.5.0", PayloadRoot: "/opt/odh/bundles/../.."}, nil
			},
			rule: privilege.RuleForbiddenBundle,
		},
		{
			name: "a payload root the manifest does not declare",
			resolve: func(string) (privilege.Bundle, error) {
				return privilege.Bundle{Identity: "hadoop-3.5.0", PayloadRoot: "/srv/bundles"}, nil
			},
			rule: privilege.RuleForbiddenBundle,
		},
		{
			name: "an artifact with no resolved bundle",
			resolve: func(string) (privilege.Bundle, error) {
				return privilege.Bundle{}, errors.New("no distribution manifest")
			},
			rule: privilege.RuleUnresolvedArtifact,
		},
		{
			name: "a native action whose executable is an absolute path",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				actionNamed(t, manifest, "namenode-transition-to-active").Executable = "/bin/sh"
			},
			rule: privilege.RuleForbiddenCommand,
		},
		{
			name: "a native action whose executable escapes its bundle",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				actionNamed(t, manifest, "namenode-transition-to-active").Executable = "bin/../../bin/sh"
			},
			rule: privilege.RuleForbiddenCommand,
		},
		{
			name: "a native action whose executable carries a wildcard",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				actionNamed(t, manifest, "namenode-transition-to-active").Executable = "bin/hdfs*"
			},
			rule: privilege.RuleForbiddenCommand,
		},
		{
			name: "a native action argument that is the ALL token",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				actionNamed(t, manifest, "namenode-safemode-enter").Arguments = []string{"ALL"}
			},
			rule: privilege.RuleForbiddenArgument,
		},
		{
			name: "a native action argument that is an interpreter flag",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				actionNamed(t, manifest, "namenode-safemode-enter").Arguments = []string{"-c", "reboot"}
			},
			rule: privilege.RuleForbiddenArgument,
		},
		{
			name: "a native action argument that names a keytab",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				actionNamed(t, manifest, "namenode-safemode-enter").Arguments = []string{"-keytab", "/etc/security/keytabs/nn.service.keytab"}
			},
			rule: privilege.RuleForbiddenArgument,
		},
		{
			name: "a native action that would run as a privileged principal",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				actionNamed(t, manifest, "namenode-transition-to-active").Account = "odh-agent"
			},
			rule: privilege.RuleForbiddenPrincipal,
		},
		{
			name: "a family whose account is a privileged principal",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				familyNamed(t, manifest, "hdfs").Account = "odh-agent"
			},
			rule: privilege.RuleForbiddenPrincipal,
		},
		{
			name: "a role instance that carries a wildcard",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				roleNamed(t, familyNamed(t, manifest, "hdfs"), "namenode").Instances.Values = []string{"nn*"}
			},
			rule: privilege.RuleForbiddenWildcard,
		},
		{
			name: "a family role that claims management authority",
			shape: func(t *testing.T, manifest *rolemanifest.Manifest) {
				roleNamed(t, familyNamed(t, manifest, "hdfs"), "namenode").Authority = "management"
			},
			rule: privilege.RuleForbiddenAuthority,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			manifest := starterSet(t)
			if testCase.shape != nil {
				testCase.shape(t, &manifest)
			}
			resolve := testResolver
			if testCase.resolve != nil {
				resolve = testCase.resolve
			}

			_, err := privilege.Emit(manifest, resolve)
			requireRefusal(t, err, testCase.rule)
		})
	}
}
