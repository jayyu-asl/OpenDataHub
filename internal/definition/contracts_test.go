package definition_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

func TestEveryShippedDefinitionValidatesAgainstTheCommittedSchema(t *testing.T) {
	shipped := validateShippedDefinitions(t, definitionsDir)

	if len(shipped) == 0 {
		t.Fatalf("%s carries no definition", definitionsDir)
	}
	if !contains(shipped, "zookeeper.json") {
		t.Fatalf("%s = %v, want the shipped ZooKeeper definition", definitionsDir, shipped)
	}
}

func TestTheDefinitionGateNamesTheFileAndTheField(t *testing.T) {
	broken := t.TempDir()
	copyDocument(t, definitionSchema, filepath.Join(broken, "definition.schema.json"))

	document := decodeDocument(t, documentSource(t, zookeeperDocument))
	unit := firstRole(t, document)["units"].([]any)[0].(map[string]any)
	unit["exec_start"] = "sh -c /bin/zkServer.sh start"
	writeDocument(t, filepath.Join(broken, "hdfs.json"), encodeDocument(t, document))

	shipped, err := validateDefinitions(broken)
	if err == nil {
		t.Fatalf("%s validated %v, want the malformed definition refused", broken, shipped)
	}
	if !strings.Contains(err.Error(), "hdfs.json") {
		t.Fatalf("err = %v, want the file named", err)
	}
	if !strings.Contains(err.Error(), "roles[0].units[0].exec_start") {
		t.Fatalf("err = %v, want the field named", err)
	}
}

func validateShippedDefinitions(t *testing.T, dir string) []string {
	t.Helper()

	shipped, err := validateDefinitions(dir)
	if err != nil {
		t.Fatalf("%s does not build: %v", dir, err)
	}
	return shipped
}

func validateDefinitions(dir string) ([]string, error) {
	schemaSource, err := os.ReadFile(filepath.Join(dir, "definition.schema.json"))
	if err != nil {
		return nil, err
	}

	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}

	shipped := make([]string, 0, len(names))
	for _, path := range names {
		if strings.HasSuffix(path, ".schema.json") {
			continue
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		parsed, err := definition.Parse(schemaSource, source)
		if err != nil {
			return shipped, &shippedFailure{file: path, err: err}
		}
		if err := requireTemplates(path, parsed); err != nil {
			return shipped, err
		}
		shipped = append(shipped, filepath.Base(path))
	}
	return shipped, nil
}

func requireTemplates(path string, parsed definition.Definition) error {
	for _, role := range parsed.Roles {
		for _, file := range role.Configuration.Files {
			template := filepath.Join(filepath.Dir(path), file.Template)
			if _, err := os.Stat(template); err != nil {
				return &shippedFailure{file: path, err: err}
			}
		}
	}
	return nil
}

type shippedFailure struct {
	file string
	err  error
}

func (f *shippedFailure) Error() string {
	return f.file + ": " + f.err.Error()
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
