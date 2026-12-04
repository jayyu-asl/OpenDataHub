package preflight_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const schemaPath = "../../contracts/host/host-contract.schema.json"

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
	if err := compiler.AddResource("host-contract.schema.json", document); err != nil {
		t.Fatalf("add schema: %v", err)
	}
	schema, err := compiler.Compile("host-contract.schema.json")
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

func TestHostContractSchemaAcceptsAPreparedHost(t *testing.T) {
	if err := validate(t, manifestFor(hostDirs(t))); err != nil {
		t.Fatalf("schema rejected a prepared host: %v", err)
	}
}

func TestHostContractSchemaRejectsAnUnpreparedHost(t *testing.T) {
	root := hostDirs(t)

	cases := []struct {
		name   string
		mutate func(m manifest)
	}{
		{
			name: "missing log directory entry",
			mutate: func(m manifest) {
				delete(m["paths"].(map[string]any), "log")
			},
		},
		{
			name: "foreign operating system",
			mutate: func(m manifest) {
				m["os_id"] = "debian"
				m["os_version"] = "12"
			},
		},
		{
			name: "unsupported enterprise linux major",
			mutate: func(m manifest) {
				m["os_id"] = "rhel"
				m["os_version"] = "7.9"
			},
		},
		{
			name: "unknown key",
			mutate: func(m manifest) {
				m["kernel"] = "5.14"
			},
		},
		{
			name: "unknown schema version",
			mutate: func(m manifest) {
				m["schema_version"] = 2
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := manifestFor(root)
			tc.mutate(m)
			if err := validate(t, m); err == nil {
				t.Fatal("schema accepted an unprepared host")
			}
		})
	}
}
