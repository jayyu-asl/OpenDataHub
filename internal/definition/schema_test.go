package definition

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadCompilesTheSchemaOnceForEveryDocument(t *testing.T) {
	schemaSource := readFixture(t, "../../contracts/definitions/definition.schema.json")
	documentSource := readFixture(t, "../../contracts/definitions/zookeeper.json")

	dir := t.TempDir()
	writeFixture(t, filepath.Join(dir, "definition.schema.json"), schemaSource)
	writeFixture(t, filepath.Join(dir, "zookeeper.json"), documentSource)
	writeFixture(t, filepath.Join(dir, "zookeeper-copy.json"), []byte(strings.Replace(string(documentSource), `"id": "zookeeper"`, `"id": "zookeeper-copy"`, 1)))
	writeFixture(t, filepath.Join(dir, "templates/zookeeper/zoo.cfg"), readFixture(t, "../../contracts/definitions/templates/zookeeper/zoo.cfg"))

	before := compiledSchemas()
	registry, err := Load(dir, filepath.Join(dir, "definition.schema.json"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if registry.Len() != 2 {
		t.Fatalf("definitions = %d, want two documents validated by one schema", registry.Len())
	}
	if compiled := compiledSchemas(); compiled != before+1 {
		t.Fatalf("compiled schemas = %d, want one compilation for the directory", compiled-before)
	}

	if _, err := Load(dir, filepath.Join(dir, "definition.schema.json")); err != nil {
		t.Fatalf("load again: %v", err)
	}
	if compiled := compiledSchemas(); compiled != before+1 {
		t.Fatalf("compiled schemas = %d, want the same schema reused", compiled-before)
	}
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return source
}

func writeFixture(t *testing.T, path string, source []byte) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, source, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
