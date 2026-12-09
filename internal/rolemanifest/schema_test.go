package rolemanifest_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	schemaPath     = "../../contracts/roles/role-manifest.schema.json"
	starterSetPath = "../../contracts/roles/starter-set.json"
)

func compileSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()

	source, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var document any
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("parse schema: %v", err)
	}

	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("role-manifest.schema.json", document); err != nil {
		t.Fatalf("add schema: %v", err)
	}
	schema, err := compiler.Compile("role-manifest.schema.json")
	if err != nil {
		t.Fatalf("compile schema: %v", err)
	}
	return schema
}

func validate(t *testing.T, document any) error {
	t.Helper()

	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	return compileSchema(t).Validate(decoded)
}

func starterSet(t *testing.T) map[string]any {
	t.Helper()

	source, err := os.ReadFile(starterSetPath)
	if err != nil {
		t.Fatalf("read starter set: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("parse starter set: %v", err)
	}
	return document
}

func family(t *testing.T, document map[string]any, name string) map[string]any {
	t.Helper()

	for _, entry := range document["families"].([]any) {
		family := entry.(map[string]any)
		if family["family"] == name {
			return family
		}
	}
	t.Fatalf("starter set has no family %q", name)
	return nil
}

func role(t *testing.T, document map[string]any, familyName, roleName string) map[string]any {
	t.Helper()

	for _, entry := range family(t, document, familyName)["roles"].([]any) {
		role := entry.(map[string]any)
		if role["role"] == roleName {
			return role
		}
	}
	t.Fatalf("family %q has no role %q", familyName, roleName)
	return nil
}

func TestStarterSetSatisfiesThePublishedSchema(t *testing.T) {
	if err := validate(t, starterSet(t)); err != nil {
		t.Fatalf("schema rejected the declared starter set: %v", err)
	}
}

func TestSchemaRefusesAShapeItCannotAdmit(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, document map[string]any)
	}{
		{
			name: "unknown key",
			mutate: func(t *testing.T, document map[string]any) {
				document["kernel"] = "5.14"
			},
		},
		{
			name: "unknown schema version",
			mutate: func(t *testing.T, document map[string]any) {
				document["schema_version"] = 3
			},
		},
		{
			name: "the old principals section instead of accounts",
			mutate: func(t *testing.T, document map[string]any) {
				delete(document, "accounts")
				document["principals"] = map[string]any{
					"a": map[string]any{"account": "odh-manager", "group": "odh-manager", "home": "/var/lib/odh-manager"},
					"b": map[string]any{"account": "odh-agent", "group": "odh-agent", "home": "/var/lib/odh-agent"},
				}
			},
		},
		{
			name: "one account keyed by the old letter",
			mutate: func(t *testing.T, document map[string]any) {
				accounts := document["accounts"].(map[string]any)
				accounts["a"] = accounts["manager"]
				delete(accounts, "manager")
			},
		},
		{
			name: "artifact reference pinning a version",
			mutate: func(t *testing.T, document map[string]any) {
				artifact := document["artifacts"].([]any)[0].(map[string]any)
				artifact["version"] = "3.5.0"
			},
		},
		{
			name: "instance carrying a wildcard",
			mutate: func(t *testing.T, document map[string]any) {
				role(t, document, "hdfs", "namenode")["instances"].(map[string]any)["values"] = []any{"nn*"}
			},
		},
		{
			name: "fixed vocabulary role without instances",
			mutate: func(t *testing.T, document map[string]any) {
				delete(role(t, document, "hdfs", "namenode")["instances"].(map[string]any), "values")
			},
		},
		{
			name: "variable-count role enumerating instances",
			mutate: func(t *testing.T, document map[string]any) {
				role(t, document, "hdfs", "datanode")["instances"].(map[string]any)["values"] = []any{"dn1"}
			},
		},
		{
			name: "management role with a variable instance count",
			mutate: func(t *testing.T, document map[string]any) {
				document["management_roles"].([]any)[0].(map[string]any)["instances"].(map[string]any)["kind"] = "variable"
			},
		},
		{
			name: "wildcard in a declared path template",
			mutate: func(t *testing.T, document map[string]any) {
				document["roots"].(map[string]any)["config"] = "/etc/odh/*"
			},
		},
		{
			name: "a role still declaring path roots",
			mutate: func(t *testing.T, document map[string]any) {
				role(t, document, "hdfs", "namenode")["path_roots"] = []any{"config", "log"}
			},
		},
		{
			name: "wildcard in an actuator executable path",
			mutate: func(t *testing.T, document map[string]any) {
				document["native_actions"].([]any)[0].(map[string]any)["executable"] = "bin/*"
			},
		},
		{
			name: "wildcard in an actuator argument",
			mutate: func(t *testing.T, document map[string]any) {
				document["native_actions"].([]any)[0].(map[string]any)["arguments"] = []any{"haadmin", "-transitionToActive", "*"}
			},
		},
		{
			name: "wildcard position outside the three admitted ones",
			mutate: func(t *testing.T, document map[string]any) {
				document["wildcards"] = []any{map[string]any{"position": "destination_root", "role": "datanode"}}
			},
		},
		{
			name: "offline repository install granted to the agent",
			mutate: func(t *testing.T, document map[string]any) {
				document["wildcards"] = []any{map[string]any{"position": "offline_repository_install", "account": "agent"}}
			},
		},
		{
			name: "role unit wildcard without a role",
			mutate: func(t *testing.T, document map[string]any) {
				document["wildcards"] = []any{map[string]any{"position": "variable_count_role_unit"}}
			},
		},
		{
			name: "keytab path in a native action",
			mutate: func(t *testing.T, document map[string]any) {
				document["native_actions"].([]any)[0].(map[string]any)["arguments"] = []any{"-keytab", "/etc/security/keytabs/hdfs.keytab"}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			document := starterSet(t)
			tc.mutate(t, document)
			if err := validate(t, document); err == nil {
				t.Fatal("schema accepted a shape it must refuse")
			}
		})
	}
}
