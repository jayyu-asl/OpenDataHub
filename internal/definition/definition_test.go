package definition_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

const (
	definitionsDir     = "../../contracts/definitions"
	definitionSchema   = "../../contracts/definitions/definition.schema.json"
	zookeeperDocument  = "../../contracts/definitions/zookeeper.json"
	definitionIdentity = "zookeeper"
)

func schemaSource(t *testing.T) []byte {
	t.Helper()

	source, err := os.ReadFile(definitionSchema)
	if err != nil {
		t.Fatalf("read the definition schema: %v", err)
	}
	return source
}

func documentSource(t *testing.T, path string) []byte {
	t.Helper()

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return source
}

func decodeDocument(t *testing.T, source []byte) map[string]any {
	t.Helper()

	var document map[string]any
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode the definition document: %v", err)
	}
	return document
}

func encodeDocument(t *testing.T, document map[string]any) []byte {
	t.Helper()

	source, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the definition document: %v", err)
	}
	return source
}

func firstRole(t *testing.T, document map[string]any) map[string]any {
	t.Helper()

	roles, ok := document["roles"].([]any)
	if !ok || len(roles) == 0 {
		t.Fatal("the definition declares no roles")
	}
	role, ok := roles[0].(map[string]any)
	if !ok {
		t.Fatalf("the first role is %T", roles[0])
	}
	return role
}

func asRefusal(t *testing.T, err error) *definition.Refusal {
	t.Helper()

	if err == nil {
		t.Fatal("the definition was accepted")
	}
	var refusal *definition.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("err = %v, want a typed definition refusal", err)
	}
	return refusal
}

func TestParseAcceptsTheShippedZooKeeperDefinition(t *testing.T) {
	parsed, err := definition.Parse(schemaSource(t), documentSource(t, zookeeperDocument))
	if err != nil {
		t.Fatalf("parse the shipped definition: %v", err)
	}

	if parsed.SchemaVersion != definition.SupportedMajor {
		t.Fatalf("schema version = %d, want the supported major", parsed.SchemaVersion)
	}
	if parsed.Identity() != (definition.Identity{ID: definitionIdentity, Major: definition.SupportedMajor}) {
		t.Fatalf("identity = %+v", parsed.Identity())
	}
	if parsed.Service == "" || parsed.Artifact != "zookeeper" {
		t.Fatalf("service = %q, artifact = %q", parsed.Service, parsed.Artifact)
	}
	if parsed.Adapter.ID == "" || parsed.Adapter.Major != definition.SupportedMajor {
		t.Fatalf("adapter = %+v", parsed.Adapter)
	}
	if parsed.Packages.Source != "odh-offline" || len(parsed.Packages.Names) != 1 || parsed.Packages.Names[0] != "zookeeper" {
		t.Fatalf("packages = %+v", parsed.Packages)
	}

	role, declared := parsed.Role("zookeeper-voter")
	if !declared {
		t.Fatalf("roles = %+v, want the voter", parsed.Roles)
	}
	if role.Authority != "foundation" || role.Account.Name != "odh-zookeeper" || role.Account.Creation != "odh_created" || role.Account.HomeRequired {
		t.Fatalf("the voter role = %+v", role)
	}
	if role.Instances.Kind != "fixed" || len(role.Instances.Values) != 3 {
		t.Fatalf("instances = %+v, want the three fixed voters", role.Instances)
	}
	if len(role.Directories) != 2 || len(role.Units) != 3 || len(role.Actions) != 1 {
		t.Fatalf("the voter declares %d directories, %d units and %d actions", len(role.Directories), len(role.Units), len(role.Actions))
	}

	surface := map[string]definition.SurfaceKey{}
	for _, key := range role.Configuration.Surface {
		surface[key.Key] = key
	}
	for _, key := range []string{"clientPort", "tickTime", "dataDir", "initLimit", "syncLimit"} {
		if _, declared := surface[key]; !declared {
			t.Fatalf("the surface declares no %s: %+v", key, role.Configuration.Surface)
		}
	}
	if port := surface["clientPort"]; port.Type != "int" || port.Min == nil || *port.Min != 1 || port.Max == nil || *port.Max != 65535 || !port.Required {
		t.Fatalf("clientPort = %+v, want a required int in 1..65535", port)
	}

	action := role.Actions[0]
	if action.ID != "zookeeper-snapshot" || action.EffectClass != "non_retryable" {
		t.Fatalf("action = %+v", action)
	}
	want := []string{"--config", "/etc/zookeeper/zookeeper-voter/conf", "snapshot"}
	if action.Actuator.Executable != "bin/zkServer.sh" || action.Actuator.User != "odh-zookeeper" || len(action.Actuator.Arguments) != len(want) {
		t.Fatalf("actuator = %+v", action.Actuator)
	}
	for index, argument := range want {
		if action.Actuator.Arguments[index] != argument {
			t.Fatalf("actuator arguments = %v, want %v", action.Actuator.Arguments, want)
		}
	}
}

func TestParseRefusesAnUnimplementedMajorNamingBothMajors(t *testing.T) {
	document := decodeDocument(t, documentSource(t, zookeeperDocument))
	document["schema_version"] = 2

	refusal := asRefusal(t, parseSource(t, encodeDocument(t, document)))
	if refusal.Code != definition.CodeUnimplementedMajor {
		t.Fatalf("code = %q, want %q", refusal.Code, definition.CodeUnimplementedMajor)
	}
	if refusal.Params["required"] != "1" || refusal.Params["present"] != "2" {
		t.Fatalf("params = %v, want the required and the present major", refusal.Params)
	}
}

func TestParseRefusesAMalformedFieldNamingIt(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(document map[string]any)
		field  string
	}{
		{
			name: "missing account creation",
			mutate: func(document map[string]any) {
				account := firstRole(t, document)["account"].(map[string]any)
				delete(account, "creation")
			},
			field: "roles[0].account.creation",
		},
		{
			name: "a mode that is not four octal digits",
			mutate: func(document map[string]any) {
				directory := firstRole(t, document)["directories"].([]any)[0].(map[string]any)
				directory["mode"] = "755"
			},
			field: "roles[0].directories[0].mode",
		},
		{
			name: "an unknown role key",
			mutate: func(document map[string]any) {
				firstRole(t, document)["owner"] = "odh-zookeeper"
			},
			field: "roles[0].owner",
		},
		{
			name: "an actuator carrying an exec_start string",
			mutate: func(document map[string]any) {
				action := firstRole(t, document)["actions"].([]any)[0].(map[string]any)
				action["actuator"].(map[string]any)["exec_start"] = "/bin/zkServer.sh snapshot"
			},
			field: "roles[0].actions[0].actuator.exec_start",
		},
		{
			name: "an unknown unit limit",
			mutate: func(document map[string]any) {
				unit := firstRole(t, document)["units"].([]any)[0].(map[string]any)
				unit["limits"].(map[string]any)["owner"] = "odh-zookeeper"
			},
			field: "roles[0].units[0].limits.owner",
		},
		{
			name: "a bound on a value that has no range",
			mutate: func(document map[string]any) {
				configuration := firstRole(t, document)["configuration"].(map[string]any)
				key := configuration["surface"].([]any)[2].(map[string]any)
				key["min"] = 1
			},
			field: "roles[0].configuration.surface[2].min",
		},
		{
			name: "an unknown top-level key",
			mutate: func(document map[string]any) {
				document["version"] = "3.9.3"
			},
			field: "version",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			document := decodeDocument(t, documentSource(t, zookeeperDocument))
			tc.mutate(document)

			refusal := asRefusal(t, parseSource(t, encodeDocument(t, document)))
			if refusal.Code != definition.CodeSchema {
				t.Fatalf("code = %q, want %q", refusal.Code, definition.CodeSchema)
			}
			if tc.field != "" && refusal.Field != tc.field {
				t.Fatalf("field = %q, want %q", refusal.Field, tc.field)
			}
			if refusal.Definition != definitionIdentity {
				t.Fatalf("definition = %q, want %q", refusal.Definition, definitionIdentity)
			}
		})
	}
}

func parseSource(t *testing.T, document []byte) error {
	t.Helper()

	_, err := definition.Parse(schemaSource(t), document)
	return err
}

func TestParseRefusesADocumentThatIsNotAnObject(t *testing.T) {
	refusal := asRefusal(t, parseSource(t, []byte(`[1, 2, 3]`)))
	if refusal.Code != definition.CodeSchema {
		t.Fatalf("code = %q, want %q", refusal.Code, definition.CodeSchema)
	}
}

func TestLoadReturnsARegistryKeyedByIdentity(t *testing.T) {
	registry, err := definition.Load(definitionsDir, definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	if registry.Len() != 7 {
		t.Fatalf("definitions = %d, want the seven shipped definitions", registry.Len())
	}

	identity := definition.Identity{ID: definitionIdentity, Major: definition.SupportedMajor}
	loaded, found := registry.Lookup(identity)
	if !found || loaded.ID != definitionIdentity {
		t.Fatalf("lookup %+v = %+v, %v", identity, loaded, found)
	}

	selected, err := registry.Select(identity)
	if err != nil {
		t.Fatalf("select the shipped definition: %v", err)
	}
	if selected.ID != definitionIdentity {
		t.Fatalf("selected %+v", selected)
	}

	refusal := asRefusal(t, selectError(t, registry, definition.Identity{ID: definitionIdentity, Major: definition.SupportedMajor + 1}))
	if refusal.Code != definition.CodeUnknownDefinition || refusal.Definition != definitionIdentity {
		t.Fatalf("refusal = %+v, want an unknown definition at the required major", refusal)
	}
	if refusal.Params["required"] != "2" || refusal.Params["present"] != "1" {
		t.Fatalf("params = %v, want the required and the present major", refusal.Params)
	}
	if _, found := registry.Lookup(definition.Identity{ID: "spark", Major: definition.SupportedMajor}); found {
		t.Fatal("the registry carries a definition it never loaded")
	}
}

func selectError(t *testing.T, registry definition.Registry, identity definition.Identity) error {
	t.Helper()

	_, err := registry.Select(identity)
	return err
}

func TestLoadRefusesAWholeDirectoryWithOneBadDefinition(t *testing.T) {
	broken := t.TempDir()
	copyDocument(t, zookeeperDocument, filepath.Join(broken, "zookeeper.json"))
	copyDocument(t, definitionSchema, filepath.Join(broken, "definition.schema.json"))

	document := decodeDocument(t, documentSource(t, zookeeperDocument))
	document["schema_version"] = 3
	writeDocument(t, filepath.Join(broken, "hdfs.json"), encodeDocument(t, document))

	registry, err := definition.Load(broken, filepath.Join(broken, "definition.schema.json"))
	refusal := asRefusal(t, err)
	if refusal.Code != definition.CodeUnimplementedMajor {
		t.Fatalf("code = %q, want %q", refusal.Code, definition.CodeUnimplementedMajor)
	}
	if refusal.Definition != "hdfs" {
		t.Fatalf("definition = %q, want the file the refusal came from", refusal.Definition)
	}
	if registry.Len() != 0 {
		t.Fatalf("the registry carries %d definitions after a refusal", registry.Len())
	}
}

func TestLoadRefusesTheSameIdentityTwice(t *testing.T) {
	twinned := t.TempDir()
	copyDocument(t, definitionSchema, filepath.Join(twinned, "definition.schema.json"))
	copyDocument(t, zookeeperDocument, filepath.Join(twinned, "a.json"))
	copyDocument(t, zookeeperDocument, filepath.Join(twinned, "b.json"))
	copyTemplates(t, twinned)

	registry, err := definition.Load(twinned, filepath.Join(twinned, "definition.schema.json"))
	refusal := asRefusal(t, err)
	if refusal.Code != definition.CodeDuplicate || refusal.Definition != definitionIdentity {
		t.Fatalf("refusal = %+v, want a duplicate definition", refusal)
	}
	if registry.Len() != 0 {
		t.Fatal("a refused directory left definitions loaded")
	}
}

func TestLoadRefusesADirectoryWithNoDefinition(t *testing.T) {
	empty := t.TempDir()
	copyDocument(t, definitionSchema, filepath.Join(empty, "definition.schema.json"))

	_, err := definition.Load(empty, filepath.Join(empty, "definition.schema.json"))
	refusal := asRefusal(t, err)
	if refusal.Code != definition.CodeNoDefinitions {
		t.Fatalf("code = %q, want %q", refusal.Code, definition.CodeNoDefinitions)
	}
}

func copyDocument(t *testing.T, from, to string) {
	t.Helper()

	source, err := os.ReadFile(from)
	if err != nil {
		t.Fatalf("read %s: %v", from, err)
	}
	writeDocument(t, to, source)
}

func copyTemplates(t *testing.T, dir string) {
	t.Helper()

	templates := filepath.Join(definitionsDir, "templates")
	err := filepath.Walk(templates, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(definitionsDir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dir, relative)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, source, 0o644)
	})
	if err != nil {
		t.Fatalf("copy the definition templates into %s: %v", dir, err)
	}
}

func writeDocument(t *testing.T, path string, source []byte) {
	t.Helper()

	if err := os.WriteFile(path, source, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
