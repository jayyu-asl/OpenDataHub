package definition

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type directoryPins struct {
	pins []Pin
}

func (p directoryPins) DefinitionPins() []Pin {
	return p.pins
}

func (p directoryPins) VerifyDocument(id string, content []byte) error {
	for _, pin := range p.pins {
		if pin.ID != id {
			continue
		}
		sum := sha256.Sum256(content)
		if reproduced := "sha256:" + hex.EncodeToString(sum[:]); reproduced != pin.Document {
			return &Refusal{Code: CodePinMismatch, Definition: id, Field: "document", Params: map[string]string{ParamPresent: reproduced}}
		}
	}
	return nil
}

func TestLoadPinnedCompilesTheSchemaOnceForEveryPinnedDocument(t *testing.T) {
	schemaSource := readFixture(t, "../../contracts/definitions/definition.schema.json")
	documentSource := readFixture(t, "../../contracts/definitions/zookeeper.json")

	dir := t.TempDir()
	writeFixture(t, filepath.Join(dir, "definition.schema.json"), schemaSource)
	writeFixture(t, filepath.Join(dir, "zookeeper.json"), documentSource)
	writeFixture(t, filepath.Join(dir, "zookeeper-copy.json"), []byte(strings.Replace(string(documentSource), `"id": "zookeeper"`, `"id": "zookeeper-copy"`, 1)))
	writeFixture(t, filepath.Join(dir, "templates/zookeeper/zoo.cfg"), readFixture(t, "../../contracts/definitions/templates/zookeeper/zoo.cfg"))

	pinned := pinEveryDocument(t, dir, "zookeeper.json", "zookeeper-copy.json")

	before := compiledSchemas()
	registry, err := LoadPinned(dir, filepath.Join(dir, "definition.schema.json"), pinned)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if registry.Len() != 2 {
		t.Fatalf("definitions = %d, want two documents validated by one schema", registry.Len())
	}
	if compiled := compiledSchemas(); compiled != before+1 {
		t.Fatalf("compiled schemas = %d, want one compilation for the directory", compiled-before)
	}

	if _, err := LoadPinned(dir, filepath.Join(dir, "definition.schema.json"), pinned); err != nil {
		t.Fatalf("load again: %v", err)
	}
	if compiled := compiledSchemas(); compiled != before+1 {
		t.Fatalf("compiled schemas = %d, want the same schema reused", compiled-before)
	}
}

func pinEveryDocument(t *testing.T, dir string, names ...string) directoryPins {
	t.Helper()

	pins := make([]Pin, 0, len(names))
	for _, name := range names {
		source := readFixture(t, filepath.Join(dir, name))
		var document struct {
			SchemaVersion int    `json:"schema_version"`
			ID            string `json:"id"`
			Adapter       struct {
				ID    string `json:"id"`
				Major int    `json:"major"`
			} `json:"adapter"`
		}
		if err := json.Unmarshal(source, &document); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		sum := sha256.Sum256(source)
		pins = append(pins, Pin{
			ID:       document.ID,
			Major:    document.SchemaVersion,
			Adapter:  Adapter{ID: document.Adapter.ID, Major: document.Adapter.Major},
			Document: "sha256:" + hex.EncodeToString(sum[:]),
		})
	}
	return directoryPins{pins: pins}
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
