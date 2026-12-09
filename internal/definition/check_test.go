package definition_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

const (
	brokenSchemaFile     = "definition.schema.json"
	brokenDefinitionFile = "zookeeper.json"
	brokenTemplateFile   = "templates/zookeeper/zoo.cfg"
	brokenTemplateRef    = "templates/zookeeper/zoo.cfg"
)

type crossFieldCase struct {
	name     string
	code     string
	field    string
	params   map[string]string
	mutate   func(t *testing.T, document map[string]any)
	relax    func(t *testing.T, subschemas map[string]any)
	template func(source string) string
}

func TestEveryCrossFieldRuleRefusesADefinitionCopy(t *testing.T) {
	for _, tc := range crossFieldCases() {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeBrokenDefinition(t, tc)
			schemaPath := filepath.Join(dir, brokenSchemaFile)

			_, err := loadPinned(dir, schemaPath, pinnedManifest(pinOf(t, dir, definitionIdentity)))
			assertCrossFieldRefusal(t, err, tc)

			if tc.template != nil {
				return
			}
			_, err = definition.Parse(documentSource(t, schemaPath), documentSource(t, filepath.Join(dir, brokenDefinitionFile)))
			assertCrossFieldRefusal(t, err, tc)
		})
	}
}

func TestTheShippedDefinitionsSatisfyEveryCrossFieldRule(t *testing.T) {
	registry, err := loadPinned(definitionsDir, definitionSchema, shippedPins(t))
	if err != nil {
		t.Fatalf("%s does not load: %v", definitionsDir, err)
	}
	if registry.Len() == 0 {
		t.Fatalf("%s carries no definition", definitionsDir)
	}
	identity := definition.Identity{ID: definitionIdentity, Major: definition.SupportedMajor}
	if _, found := registry.Lookup(identity); !found {
		t.Fatalf("%s does not carry %s", definitionsDir, identity)
	}
}

func TestATemplateBindingASecretReferenceIsAccepted(t *testing.T) {
	tc := crossFieldCase{
		mutate: func(t *testing.T, document map[string]any) {
			configuration := firstRole(t, document)["configuration"].(map[string]any)
			surface := configuration["surface"].([]any)
			configuration["surface"] = append(surface, map[string]any{
				"key":      "adminPassword",
				"type":     "secret_ref",
				"required": true,
			})
		},
		template: func(source string) string {
			return source + "adminPassword={zookeeper-admin-password}\n"
		},
	}

	dir := writeBrokenDefinition(t, tc)
	if _, err := loadPinned(dir, filepath.Join(dir, brokenSchemaFile), pinnedManifest(pinOf(t, dir, definitionIdentity))); err != nil {
		t.Fatalf("a template binding a secret reference was refused: %v", err)
	}
}

func TestAVariableCountFamilyCarryingTheMarkerIsAccepted(t *testing.T) {
	tc := crossFieldCase{
		mutate: func(t *testing.T, document map[string]any) {
			firstRole(t, document)["instances"] = map[string]any{"kind": "variable", "wildcard": "W1"}
		},
	}

	dir := writeBrokenDefinition(t, tc)
	if _, err := loadPinned(dir, filepath.Join(dir, brokenSchemaFile), pinnedManifest(pinOf(t, dir, definitionIdentity))); err != nil {
		t.Fatalf("a marked variable-count family was refused: %v", err)
	}
}

func TestAnActuatorArgumentNamingAConfigPathIsAccepted(t *testing.T) {
	tc := crossFieldCase{
		mutate: func(t *testing.T, document map[string]any) {
			roleActuator(t, document)["arguments"] = []any{"--config", "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg"}
		},
	}

	dir := writeBrokenDefinition(t, tc)
	if _, err := loadPinned(dir, filepath.Join(dir, brokenSchemaFile), pinnedManifest(pinOf(t, dir, definitionIdentity))); err != nil {
		t.Fatalf("an actuator naming a config path was refused: %v", err)
	}
}

func TestTheSchemaRefusesAMarkerOtherThanW1(t *testing.T) {
	tc := crossFieldCase{
		mutate: func(t *testing.T, document map[string]any) {
			firstRole(t, document)["instances"].(map[string]any)["wildcard"] = "W2"
		},
	}

	dir := writeBrokenDefinition(t, tc)
	_, err := loadPinned(dir, filepath.Join(dir, brokenSchemaFile), pinnedManifest(pinOf(t, dir, definitionIdentity)))
	refusal := asRefusal(t, err)
	if refusal.Code != definition.CodeSchema {
		t.Fatalf("code = %q, want %q", refusal.Code, definition.CodeSchema)
	}
	if refusal.Field != "roles[0].instances.wildcard" {
		t.Fatalf("field = %q, want the wildcard marker", refusal.Field)
	}
}

func assertCrossFieldRefusal(t *testing.T, err error, tc crossFieldCase) {
	t.Helper()

	refusal := asRefusal(t, err)
	if refusal.Code != tc.code {
		t.Fatalf("code = %q, want %q", refusal.Code, tc.code)
	}
	if refusal.Field != tc.field {
		t.Fatalf("field = %q, want %q", refusal.Field, tc.field)
	}
	if refusal.Definition != definitionIdentity {
		t.Fatalf("definition = %q, want %q", refusal.Definition, definitionIdentity)
	}
	for name, wanted := range tc.params {
		if refusal.Params[name] != wanted {
			t.Fatalf("params[%s] = %q, want %q (%v)", name, refusal.Params[name], wanted, refusal.Params)
		}
	}
}

func writeBrokenDefinition(t *testing.T, tc crossFieldCase) string {
	t.Helper()

	dir := t.TempDir()
	schema := schemaSource(t)
	if tc.relax != nil {
		document := decodeDocument(t, schema)
		subschemas, ok := document["$defs"].(map[string]any)
		if !ok {
			t.Fatal("the definition schema declares no $defs")
		}
		tc.relax(t, subschemas)
		schema = encodeDocument(t, document)
	}
	writeDocument(t, filepath.Join(dir, brokenSchemaFile), schema)

	document := decodeDocument(t, documentSource(t, zookeeperDocument))
	tc.mutate(t, document)
	writeDocument(t, filepath.Join(dir, brokenDefinitionFile), encodeDocument(t, document))

	template := documentSource(t, filepath.Join(definitionsDir, brokenTemplateFile))
	if tc.template != nil {
		template = []byte(tc.template(string(template)))
	}
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(brokenTemplateFile)), 0o755); err != nil {
		t.Fatalf("create the template directory: %v", err)
	}
	writeDocument(t, filepath.Join(dir, brokenTemplateFile), template)
	return dir
}

func crossFieldCases() []crossFieldCase {
	return []crossFieldCase{
		{
			name:   "a native action with no actuator",
			code:   "action_without_actuator",
			field:  "roles[0].actions[0].actuator",
			params: map[string]string{"action": "zookeeper-setquota"},
			mutate: func(t *testing.T, document map[string]any) {
				roleAction(t, document)["actuator"] = map[string]any{}
			},
			relax: func(t *testing.T, subschemas map[string]any) {
				delete(subschema(t, subschemas, "actuator"), "required")
			},
		},
		{
			name:   "a native action whose actuator asks an interpreter for a command",
			code:   "action_exec_start_not_literal",
			field:  "roles[0].actions[0].actuator.arguments[0]",
			params: map[string]string{"action": "zookeeper-setquota", "token": "-c"},
			mutate: func(t *testing.T, document map[string]any) {
				roleActuator(t, document)["arguments"] = []any{"-c", "snapshot"}
			},
		},
		{
			name:   "a native action whose actuator runs a shell",
			code:   "action_exec_start_not_literal",
			field:  "roles[0].actions[0].actuator.executable",
			params: map[string]string{"action": "zookeeper-setquota", "token": "{payload}/bin/bash"},
			mutate: func(t *testing.T, document map[string]any) {
				roleActuator(t, document)["executable"] = "bin/bash"
			},
		},
		{
			name:   "a native action whose actuator runs env",
			code:   "action_exec_start_not_literal",
			field:  "roles[0].actions[0].actuator.arguments[0]",
			params: map[string]string{"action": "zookeeper-setquota", "token": "env"},
			mutate: func(t *testing.T, document map[string]any) {
				roleActuator(t, document)["arguments"] = []any{"env", "snapshot"}
			},
		},
		{
			name:   "a native action whose actuator names an interpreter by its path",
			code:   "action_exec_start_not_literal",
			field:  "roles[0].actions[0].actuator.arguments[1]",
			params: map[string]string{"action": "zookeeper-setquota", "token": "/usr/bin/python3"},
			mutate: func(t *testing.T, document map[string]any) {
				roleActuator(t, document)["arguments"] = []any{"--config", "/usr/bin/python3"}
			},
		},
		{
			name:   "a native action whose actuator runs find -exec",
			code:   "action_exec_start_not_literal",
			field:  "roles[0].actions[0].actuator.arguments[0]",
			params: map[string]string{"action": "zookeeper-setquota", "token": "find"},
			mutate: func(t *testing.T, document map[string]any) {
				roleActuator(t, document)["arguments"] = []any{"find", "-exec", "snapshot"}
			},
		},
		{
			name:   "a native action whose actuator carries a redirection",
			code:   "action_exec_start_not_literal",
			field:  "roles[0].actions[0].actuator.arguments[0]",
			params: map[string]string{"action": "zookeeper-setquota", "token": "snapshot>out"},
			mutate: func(t *testing.T, document map[string]any) {
				roleActuator(t, document)["arguments"] = []any{"snapshot>out"}
			},
			relax: func(t *testing.T, subschemas map[string]any) {
				delete(subschema(t, subschemas, "argument"), "pattern")
			},
		},
		{
			name:   "a native action whose actuator names a keytab",
			code:   "action_exec_start_not_literal",
			field:  "roles[0].actions[0].actuator.arguments[0]",
			params: map[string]string{"action": "zookeeper-setquota", "token": "/etc/security/keytabs/nn.keytab"},
			mutate: func(t *testing.T, document map[string]any) {
				roleActuator(t, document)["arguments"] = []any{"/etc/security/keytabs/nn.keytab"}
			},
			relax: func(t *testing.T, subschemas map[string]any) {
				delete(subschema(t, subschemas, "argument"), "not")
			},
		},
		{
			name:   "a declared directory with no owner",
			code:   "path_without_owner",
			field:  "roles[0].directories[0].owner",
			params: map[string]string{"path": "/etc/zookeeper/zookeeper-voter/conf"},
			mutate: func(t *testing.T, document map[string]any) {
				delete(roleDirectory(t, document, 0), "owner")
			},
			relax: func(t *testing.T, subschemas map[string]any) {
				delete(subschema(t, subschemas, "directory"), "required")
			},
		},
		{
			name:   "a declared directory with no group",
			code:   "path_without_group",
			field:  "roles[0].directories[0].group",
			params: map[string]string{"path": "/etc/zookeeper/zookeeper-voter/conf"},
			mutate: func(t *testing.T, document map[string]any) {
				delete(roleDirectory(t, document, 0), "group")
			},
			relax: func(t *testing.T, subschemas map[string]any) {
				delete(subschema(t, subschemas, "directory"), "required")
			},
		},
		{
			name:   "a declared directory with no mode",
			code:   "path_without_mode",
			field:  "roles[0].directories[0].mode",
			params: map[string]string{"path": "/etc/zookeeper/zookeeper-voter/conf"},
			mutate: func(t *testing.T, document map[string]any) {
				delete(roleDirectory(t, document, 0), "mode")
			},
			relax: func(t *testing.T, subschemas map[string]any) {
				delete(subschema(t, subschemas, "directory"), "required")
			},
		},
		{
			name:   "a declared directory whose path traverses",
			code:   "path_not_literal",
			field:  "roles[0].directories[0].path",
			params: map[string]string{"path": "/etc/zookeeper/../zookeeper/conf"},
			mutate: func(t *testing.T, document map[string]any) {
				roleDirectory(t, document, 0)["path"] = "/etc/zookeeper/../zookeeper/conf"
			},
		},
		{
			name:   "a rendered configuration file whose path traverses",
			code:   "path_not_literal",
			field:  "roles[0].configuration.files[0].path",
			params: map[string]string{"path": "/etc/zookeeper/../zoo.cfg"},
			mutate: func(t *testing.T, document map[string]any) {
				configurationFile(t, document, 0)["path"] = "/etc/zookeeper/../zoo.cfg"
			},
		},
		{
			name:   "an existing account that asks for a home",
			code:   "account_not_admitted",
			field:  "roles[0].account.home_required",
			params: map[string]string{"role": "zookeeper-voter", "account": "odh-zookeeper"},
			mutate: func(t *testing.T, document map[string]any) {
				account := roleAccount(t, document)
				account["creation"] = "existing"
				account["home_required"] = true
			},
		},
		{
			name:   "an account that is neither created by ODH nor admitted as existing",
			code:   "account_not_admitted",
			field:  "roles[0].account.creation",
			params: map[string]string{"role": "zookeeper-voter", "account": "odh-zookeeper"},
			mutate: func(t *testing.T, document map[string]any) {
				roleAccount(t, document)["creation"] = "packaged"
			},
			relax: func(t *testing.T, subschemas map[string]any) {
				account := subschema(t, subschemas, "account")["properties"].(map[string]any)
				delete(account["creation"].(map[string]any), "enum")
			},
		},
		{
			name:   "an ODH-created account that names no group",
			code:   "account_not_admitted",
			field:  "roles[0].account.group",
			params: map[string]string{"role": "zookeeper-voter", "account": "odh-zookeeper"},
			mutate: func(t *testing.T, document map[string]any) {
				delete(roleAccount(t, document), "group")
			},
			relax: func(t *testing.T, subschemas map[string]any) {
				delete(subschema(t, subschemas, "account"), "required")
			},
		},
		{
			name:   "a variable-count family the privilege generator cannot mark",
			code:   "variable_family_unmarked",
			field:  "roles[0].instances.wildcard",
			params: map[string]string{"role": "zookeeper-voter", "kind": "variable"},
			mutate: func(t *testing.T, document map[string]any) {
				firstRole(t, document)["instances"] = map[string]any{"kind": "variable"}
			},
		},
		{
			name:   "a fixed family carrying the variable-count marker",
			code:   "variable_family_unmarked",
			field:  "roles[0].instances.wildcard",
			params: map[string]string{"role": "zookeeper-voter", "wildcard": "W1"},
			mutate: func(t *testing.T, document map[string]any) {
				firstRole(t, document)["instances"].(map[string]any)["wildcard"] = "W1"
			},
		},
		{
			name:   "a template key the surface does not declare",
			code:   "template_key_outside_surface",
			field:  "roles[0].configuration.files[0].template",
			params: map[string]string{"template": brokenTemplateRef, "key": "maxClientCnxns"},
			mutate: func(t *testing.T, document map[string]any) {},
			template: func(source string) string {
				return source + "maxClientCnxns=60\n"
			},
		},
		{
			name:   "a required surface key the template never binds",
			code:   "surface_key_unbound",
			field:  "roles[0].configuration.surface",
			params: map[string]string{"role": "zookeeper-voter", "key": "clientPort"},
			mutate: func(t *testing.T, document map[string]any) {},
			template: func(source string) string {
				return strings.Replace(source, "clientPort=2181\n", "", 1)
			},
		},
		{
			name:   "a secret reference bound to a literal",
			code:   "secret_ref_not_a_reference",
			field:  "roles[0].configuration.files[0].template",
			params: map[string]string{"template": brokenTemplateRef, "key": "adminPassword"},
			mutate: func(t *testing.T, document map[string]any) {
				configuration := firstRole(t, document)["configuration"].(map[string]any)
				surface := configuration["surface"].([]any)
				configuration["surface"] = append(surface, map[string]any{
					"key":      "adminPassword",
					"type":     "secret_ref",
					"required": true,
				})
			},
			template: func(source string) string {
				return source + "adminPassword=hunter2\n"
			},
		},
		{
			name:   "a unit that runs as an account other than the role's",
			code:   "unit_user_not_role_account",
			field:  "roles[0].units[0].user",
			params: map[string]string{"role": "zookeeper-voter", "account": "odh-zookeeper", "user": "root"},
			mutate: func(t *testing.T, document map[string]any) {
				roleUnit(t, document, 0)["user"] = "root"
			},
		},
		{
			name:   "an actuator that runs as an account other than the role's",
			code:   "actuator_user_not_role_account",
			field:  "roles[0].actions[0].actuator.user",
			params: map[string]string{"action": "zookeeper-setquota", "account": "odh-zookeeper", "user": "root"},
			mutate: func(t *testing.T, document map[string]any) {
				roleActuator(t, document)["user"] = "root"
			},
		},
		{
			name:   "a native action addressing an instance the role does not declare",
			code:   "fixed_instance_outside_definition",
			field:  "roles[0].actions[0].instances[0]",
			params: map[string]string{"action": "zookeeper-setquota", "role": "zookeeper-voter", "instance": "zk4"},
			mutate: func(t *testing.T, document map[string]any) {
				roleAction(t, document)["instances"] = []any{"zk4"}
			},
		},
		{
			name:   "a fixed instance declared twice",
			code:   "fixed_instance_duplicate",
			field:  "roles[0].instances.values",
			params: map[string]string{"role": "zookeeper-voter", "instance": "zk1"},
			mutate: func(t *testing.T, document map[string]any) {
				firstRole(t, document)["instances"].(map[string]any)["values"] = []any{"zk1", "zk1", "zk3"}
			},
			relax: func(t *testing.T, subschemas map[string]any) {
				instances := subschema(t, subschemas, "instances")["properties"].(map[string]any)
				delete(instances["values"].(map[string]any), "uniqueItems")
			},
		},
		{
			name:   "two roles of one definition that want different accounts",
			code:   "family_account_mismatch",
			field:  "roles[1].account.home_required",
			params: map[string]string{"role": "zookeeper-observer", "account": "odh-zookeeper"},
			mutate: func(t *testing.T, document map[string]any) {
				second := decodeDocument(t, encodeDocument(t, firstRole(t, document)))
				second["role"] = "zookeeper-observer"
				second["account"].(map[string]any)["home_required"] = true
				document["roles"] = append(document["roles"].([]any), second)
			},
		},
	}
}

func subschema(t *testing.T, subschemas map[string]any, name string) map[string]any {
	t.Helper()

	found, ok := subschemas[name].(map[string]any)
	if !ok {
		t.Fatalf("the definition schema declares no $defs/%s", name)
	}
	return found
}

func roleAccount(t *testing.T, document map[string]any) map[string]any {
	t.Helper()

	return firstRole(t, document)["account"].(map[string]any)
}

func roleDirectory(t *testing.T, document map[string]any, position int) map[string]any {
	t.Helper()

	directories := firstRole(t, document)["directories"].([]any)
	if position >= len(directories) {
		t.Fatalf("the first role declares %d directories", len(directories))
	}
	return directories[position].(map[string]any)
}

func roleUnit(t *testing.T, document map[string]any, position int) map[string]any {
	t.Helper()

	units := firstRole(t, document)["units"].([]any)
	if position >= len(units) {
		t.Fatalf("the first role declares %d units", len(units))
	}
	return units[position].(map[string]any)
}

func roleAction(t *testing.T, document map[string]any) map[string]any {
	t.Helper()

	actions := firstRole(t, document)["actions"].([]any)
	if len(actions) == 0 {
		t.Fatal("the first role declares no action")
	}
	return actions[0].(map[string]any)
}

func roleActuator(t *testing.T, document map[string]any) map[string]any {
	t.Helper()

	return roleAction(t, document)["actuator"].(map[string]any)
}

func configurationFile(t *testing.T, document map[string]any, position int) map[string]any {
	t.Helper()

	configuration := firstRole(t, document)["configuration"].(map[string]any)
	files := configuration["files"].([]any)
	if position >= len(files) {
		t.Fatalf("the first role declares %d configuration files", len(files))
	}
	return files[position].(map[string]any)
}
