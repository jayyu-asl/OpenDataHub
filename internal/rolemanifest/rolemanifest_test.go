package rolemanifest_test

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func schemaSource(t *testing.T) []byte {
	t.Helper()

	source, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	return source
}

func parse(t *testing.T, document map[string]any) (rolemanifest.Manifest, error) {
	t.Helper()

	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return rolemanifest.Parse(body, schemaSource(t))
}

func requireRefusal(t *testing.T, err error, rule string) {
	t.Helper()

	if err == nil {
		t.Fatalf("manifest accepted a shape that must be refused by %s", rule)
	}
	var refusal *rolemanifest.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("refusal is not a rolemanifest.Refusal: %v", err)
	}
	if refusal.Rule != rule {
		t.Fatalf("refusal rule = %q, want %q: %v", refusal.Rule, rule, err)
	}
}

func TestTheDeclaredStarterSetLoads(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	if manifest.Accounts[rolemanifest.Manager].Name != "odh-manager" {
		t.Fatalf("the manager's account = %q, want odh-manager", manifest.Accounts[rolemanifest.Manager].Name)
	}
	if manifest.Accounts[rolemanifest.Agent].Name != "odh-agent" {
		t.Fatalf("the agent's account = %q, want odh-agent", manifest.Accounts[rolemanifest.Agent].Name)
	}
	if len(manifest.Families) != 7 {
		t.Fatalf("families = %d, want 7", len(manifest.Families))
	}
	if len(manifest.NativeActions) != 8 {
		t.Fatalf("native actions = %d, want 8", len(manifest.NativeActions))
	}
}

func TestAnUnknownFamilyIsRefused(t *testing.T) {
	document := starterSet(t)
	family(t, document, "hdfs")["family"] = "spark"

	_, err := parse(t, document)
	requireRefusal(t, err, rolemanifest.RuleUnknownFamily)
}

func TestAnInstanceOutsideTheFixedVocabularyIsRefused(t *testing.T) {
	document := starterSet(t)
	role(t, document, "hdfs", "namenode")["instances"].(map[string]any)["values"] = []any{"nn1", "nn3"}

	_, err := parse(t, document)
	requireRefusal(t, err, rolemanifest.RuleInstanceVocabulary)
}

func TestAnUnboundedVariableCountRoleWithoutADeclaredFamilyWildcardIsRefused(t *testing.T) {
	document := starterSet(t)
	document["wildcards"] = []any{map[string]any{"position": "bundle_subtree_install"}}

	_, err := parse(t, document)
	requireRefusal(t, err, rolemanifest.RuleFamilyWildcard)
}

func TestAShapeThatWouldRequireAForbiddenWildcardPositionIsRefused(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, document map[string]any)
	}{
		{
			name: "wildcard declared for a fixed vocabulary role",
			mutate: func(t *testing.T, document map[string]any) {
				document["wildcards"] = append(document["wildcards"].([]any),
					map[string]any{"position": "variable_count_role_unit", "role": "namenode"})
			},
		},
		{
			name: "wildcard declared for a management singleton",
			mutate: func(t *testing.T, document map[string]any) {
				document["wildcards"] = append(document["wildcards"].([]any),
					map[string]any{"position": "variable_count_role_unit", "role": "agent"})
			},
		},
		{
			name: "native action on a variable-count role",
			mutate: func(t *testing.T, document map[string]any) {
				action := document["native_actions"].([]any)[0].(map[string]any)
				action["role"] = "datanode"
				action["instances"] = []any{"nn1"}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			document := starterSet(t)
			tc.mutate(t, document)
			_, err := parse(t, document)
			requireRefusal(t, err, rolemanifest.RuleForbiddenWildcard)
		})
	}
}

func TestANativeActionOutsideItsFamilyIsRefused(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, document map[string]any)
		rule   string
	}{
		{
			name: "role of another family",
			mutate: func(t *testing.T, document map[string]any) {
				document["native_actions"].([]any)[0].(map[string]any)["role"] = "resourcemanager"
			},
			rule: rolemanifest.RuleActionScope,
		},
		{
			name: "artifact of another family",
			mutate: func(t *testing.T, document map[string]any) {
				document["native_actions"].([]any)[0].(map[string]any)["artifact"] = "trino"
			},
			rule: rolemanifest.RuleActionScope,
		},
		{
			name: "account of another family",
			mutate: func(t *testing.T, document map[string]any) {
				document["native_actions"].([]any)[0].(map[string]any)["account"] = "odh-yarn"
			},
			rule: rolemanifest.RuleActionScope,
		},
		{
			name: "instance the role does not declare",
			mutate: func(t *testing.T, document map[string]any) {
				document["native_actions"].([]any)[0].(map[string]any)["instances"] = []any{"rm1"}
			},
			rule: rolemanifest.RuleInstanceScope,
		},
		{
			name: "executable reaching above the bundle",
			mutate: func(t *testing.T, document map[string]any) {
				document["native_actions"].([]any)[0].(map[string]any)["executable"] = "bin/../../etc/hdfs"
			},
			rule: rolemanifest.RulePathTraversal,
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

func TestAWildcardForAnUndeclaredRoleIsRefused(t *testing.T) {
	document := starterSet(t)
	document["wildcards"] = append(document["wildcards"].([]any),
		map[string]any{"position": "variable_count_role_unit", "role": "nodemanager-extra"})

	_, err := parse(t, document)
	requireRefusal(t, err, rolemanifest.RuleUnknownRole)
}

func TestAHostAccountThatWouldBecomeAComponentIdentityIsRefused(t *testing.T) {
	document := starterSet(t)
	document["accounts"].(map[string]any)["agent"].(map[string]any)["name"] = "odh-hdfs"

	_, err := parse(t, document)
	requireRefusal(t, err, rolemanifest.RuleAccountIdentity)
}

func TestADuplicateRoleIsRefused(t *testing.T) {
	document := starterSet(t)
	roles := family(t, document, "yarn")["roles"].([]any)
	roles = append(roles, roles[0])
	family(t, document, "yarn")["roles"] = roles

	_, err := parse(t, document)
	requireRefusal(t, err, rolemanifest.RuleDuplicate)
}

func TestAnUndeclaredArtifactReferenceIsRefused(t *testing.T) {
	document := starterSet(t)
	family(t, document, "hdfs")["artifact"] = "hadoop-3.5.0"

	_, err := parse(t, document)
	requireRefusal(t, err, rolemanifest.RuleUnknownArtifact)
}

func TestAnUnreadableManifestIsRefused(t *testing.T) {
	if _, err := rolemanifest.Load("does-not-exist.json", schemaPath); err == nil {
		t.Fatal("loader accepted a manifest that is not there")
	}
}

func TestAManifestThatDoesNotSatisfyThePublishedSchemaIsRefused(t *testing.T) {
	document := starterSet(t)
	document["schema_version"] = 3

	_, err := parse(t, document)
	requireRefusal(t, err, rolemanifest.RuleSchema)
}

func TestEveryRoleInstanceCarriesItsDerivedUnitAndAccount(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	instances := manifest.RoleInstances()
	var found bool
	for _, instance := range instances {
		if instance.Role != "namenode" || instance.Instance != "nn1" {
			continue
		}
		found = true
		if instance.Unit != "odh-namenode-nn1.service" {
			t.Fatalf("namenode nn1 unit = %q, want odh-namenode-nn1.service", instance.Unit)
		}
		if instance.Account != "odh-hdfs" || instance.Group != "odh-hdfs" {
			t.Fatalf("namenode nn1 identity = %q/%q, want odh-hdfs/odh-hdfs", instance.Account, instance.Group)
		}
		if instance.Family != "hdfs" || instance.Authority != rolemanifest.AuthorityDataPlane {
			t.Fatalf("namenode nn1 family/authority = %q/%q", instance.Family, instance.Authority)
		}
	}
	if !found {
		t.Fatal("the declared starter set places no namenode nn1 instance")
	}

	if len(instances) != 18 {
		t.Fatalf("role instances = %d, want the 16 fixed-vocabulary instances and the two management singletons", len(instances))
	}
}

func TestAVariableCountRoleIsNotEnumerated(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	variable := manifest.VariableCountRoles()
	names := make([]string, 0, len(variable))
	for _, entry := range variable {
		names = append(names, entry.Role)
	}
	if len(names) != 3 {
		t.Fatalf("variable-count roles = %v, want datanode, nodemanager and trino-worker", names)
	}
	for _, want := range []string{"datanode", "nodemanager", "trino-worker"} {
		var present bool
		for _, name := range names {
			if name == want {
				present = true
			}
		}
		if !present {
			t.Fatalf("variable-count roles = %v, want %q among them", names, want)
		}
	}
}

func TestAVariableCountRoleInstanceIsExpandedFromItsDeclaredFamily(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	expanded, found := manifest.RoleInstance("datanode", "dn7")
	if !found {
		t.Fatal("the declared starter set expands no datanode dn7 instance")
	}
	if expanded.Instance != "dn7" || expanded.Unit != "odh-datanode-dn7.service" {
		t.Fatalf("datanode dn7 = %+v, want the instance and its derived unit", expanded)
	}
	if expanded.Family != "hdfs" || expanded.Authority != rolemanifest.AuthorityDataPlane || expanded.Artifact != "hadoop" {
		t.Fatalf("datanode dn7 family/authority/artifact = %q/%q/%q", expanded.Family, expanded.Authority, expanded.Artifact)
	}
	if expanded.Account != "odh-hdfs" || expanded.Group != "odh-hdfs" || !expanded.HomeRequired {
		t.Fatalf("datanode dn7 identity = %q/%q home required %t", expanded.Account, expanded.Group, expanded.HomeRequired)
	}
	if expanded.Management {
		t.Fatalf("datanode dn7 = %+v, want no management role", expanded)
	}

	if _, found := manifest.RoleInstance("datanode", ""); found {
		t.Fatal("a variable-count role expanded an empty instance")
	}
	if _, found := manifest.RoleInstance("no-such-role", "dn7"); found {
		t.Fatal("an undeclared role expanded an instance")
	}
}

func TestTheWildcardInstanceOfAVariableCountRoleIsItsDeclaredUnitPattern(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	patterns := manifest.RoleInstancePatterns()
	if len(patterns) != 3 {
		t.Fatalf("variable-count patterns = %+v, want datanode, nodemanager and trino-worker", patterns)
	}
	for _, variable := range manifest.VariableCountRoles() {
		var matched bool
		for _, pattern := range patterns {
			if pattern.Role != variable.Role {
				continue
			}
			matched = true
			if pattern.Instance != rolemanifest.WildcardInstance || pattern.Unit != variable.UnitPattern {
				t.Fatalf("%s pattern = %+v, want the wildcard instance and the declared unit pattern %q", variable.Role, pattern, variable.UnitPattern)
			}
			if pattern.Authority != variable.Authority || pattern.Account != variable.Account {
				t.Fatalf("%s pattern = %+v, want the declared authority and account", variable.Role, pattern)
			}
		}
		if !matched {
			t.Fatalf("variable-count role %s carries no pattern", variable.Role)
		}
	}
}

func TestAnActuatorCarriesALiteralCommandPerInstance(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	action, found := manifest.NativeAction("namenode-transition-to-active")
	if !found {
		t.Fatal("the declared starter set has no namenode transition action")
	}
	if unit := action.ActuatorUnitName("nn2"); unit != "odh-hdfs-actuator-namenode-transition-to-active@nn2.service" {
		t.Fatalf("actuator unit = %q", unit)
	}
	arguments := action.ArgumentsFor("nn2")
	want := []string{"haadmin", "-transitionToActive", "nn2"}
	if len(arguments) != len(want) {
		t.Fatalf("arguments = %v, want %v", arguments, want)
	}
	for index, argument := range want {
		if arguments[index] != argument {
			t.Fatalf("arguments = %v, want %v", arguments, want)
		}
	}
	if action.Account != "odh-hdfs" {
		t.Fatalf("actuator account = %q, want odh-hdfs", action.Account)
	}
}

func TestTheRoleInstanceIdStaysAnIdentityAndCarriesNoPath(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	instance, found := manifest.RoleInstance("namenode", "nn1")
	if !found {
		t.Fatal("the declared starter set places no namenode nn1 instance")
	}
	id := manifest.InstanceID("cluster-a", instance)
	if id != "cluster-a-namenode-nn1" {
		t.Fatalf("role instance id = %q, want cluster-a-namenode-nn1", id)
	}
	want := []rolemanifest.Directory{
		{Path: "/etc/hadoop/namenode/conf", Kind: rolemanifest.DirectoryConfiguration},
		{Path: "/var/log/odh-hdfs", Kind: rolemanifest.DirectoryLog},
	}
	if len(instance.Directories) != len(want) {
		t.Fatalf("namenode nn1 directories = %+v", instance.Directories)
	}
	for index, directory := range want {
		if instance.Directories[index] != directory {
			t.Fatalf("directory %d = %+v, want %+v", index, instance.Directories[index], directory)
		}
		if strings.Contains(directory.Path, id) || strings.ContainsAny(directory.Path, "*?[]") {
			t.Fatalf("the directory %s is not a literal path free of the instance identity", directory.Path)
		}
	}
}

func TestAManagementRoleCarriesItsConfigurationDirectoriesAndItsLogDirectory(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	agent, found := manifest.RoleInstance("agent", "")
	if !found {
		t.Fatal("the declared starter set places no agent singleton")
	}
	want := []rolemanifest.Directory{
		{Path: "/etc/odh-agent/conf", Kind: rolemanifest.DirectoryConfiguration},
		{Path: "/etc/odh-agent/ca", Kind: rolemanifest.DirectoryConfiguration},
		{Path: "/var/log/odh-agent", Kind: rolemanifest.DirectoryLog},
	}
	if len(agent.Directories) != len(want) {
		t.Fatalf("agent directories = %+v", agent.Directories)
	}
	for index, directory := range want {
		if agent.Directories[index] != directory {
			t.Fatalf("directory %d = %+v, want %+v", index, agent.Directories[index], directory)
		}
	}
}

func TestTheDeclaredDirectoriesAreRenderedLiterallyFromTheTemplates(t *testing.T) {
	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	if path := manifest.ConfigurationPath("hadoop", "namenode"); path != "/etc/hadoop/namenode/conf" {
		t.Fatalf("hadoop namenode configuration path = %q", path)
	}
	if path := manifest.ConfigurationPath("hive", "hive-metastore"); path != "/etc/hive/hive-metastore/conf" {
		t.Fatalf("hive metastore configuration path = %q", path)
	}
	if path := manifest.LogPath("odh-manager"); path != "/var/log/odh-manager" {
		t.Fatalf("manager log path = %q", path)
	}
	if directories := manifest.ConfigurationDirectories(); len(directories) != 14 {
		t.Fatalf("configuration directories = %v, want the ten component roles and the four management directories", directories)
	}
	if directories := manifest.LogDirectories(); len(directories) != 9 {
		t.Fatalf("log directories = %v, want one per account", directories)
	}
	for _, directory := range append(manifest.ConfigurationDirectories(), manifest.LogDirectories()...) {
		if strings.ContainsAny(directory, "{}*?[]") {
			t.Fatalf("the declared directory %s is not literal", directory)
		}
	}
	if _, ok := manifest.Roots.Get("payload"); !ok {
		t.Fatal("the declared starter set has no payload root")
	}
	if _, ok := manifest.Roots.Get("config"); ok {
		t.Fatal("roots admitted a template as a literal root")
	}
	if _, ok := manifest.Roots.Get("nowhere"); ok {
		t.Fatal("roots admitted an undeclared root name")
	}
}
