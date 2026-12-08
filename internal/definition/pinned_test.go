package definition_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

const (
	distributionManifestPath = "../../contracts/distribution/distribution-manifest.json"
	distributionSchemaPath   = "../../contracts/distribution/distribution-manifest.schema.json"
	syntheticDefinitionFile  = "synthetic.json"
)

func shippedPins(t *testing.T) distribution.Manifest {
	t.Helper()

	pinned, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	return pinned
}

func pinnedManifest(pins ...definition.Pin) distribution.Manifest {
	return distribution.Manifest{Definitions: pins}
}

func pinOf(t *testing.T, dir, id string) definition.Pin {
	t.Helper()

	source, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil {
		t.Fatalf("read the definition to pin: %v", err)
	}
	var document struct {
		SchemaVersion int                `json:"schema_version"`
		ID            string             `json:"id"`
		Adapter       definition.Adapter `json:"adapter"`
	}
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode the definition to pin: %v", err)
	}
	return definition.Pin{
		ID:       document.ID,
		Major:    document.SchemaVersion,
		Adapter:  document.Adapter,
		Document: digestOf(source),
	}
}

func pinOfFile(t *testing.T, dir, name, id string) definition.Pin {
	t.Helper()

	source, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read the definition to pin: %v", err)
	}
	var document struct {
		SchemaVersion int                `json:"schema_version"`
		Adapter       definition.Adapter `json:"adapter"`
	}
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode the definition to pin: %v", err)
	}
	return definition.Pin{
		ID:       id,
		Major:    document.SchemaVersion,
		Adapter:  document.Adapter,
		Document: digestOf(source),
	}
}

func digestOf(source []byte) string {
	sum := sha256.Sum256(source)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func loadPinned(dir, schemaPath string, pinned distribution.Manifest) (definition.Registry, error) {
	return definition.LoadPinned(dir, schemaPath, pinned)
}

func asDefinitionRefusal(t *testing.T, err error) *definition.Refusal {
	t.Helper()

	var refusal *definition.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error %v is not a typed definition refusal", err)
	}
	return refusal
}

func TestThePinnedDistributionLoadsOnlyTheDefinitionsItPins(t *testing.T) {
	pinned := shippedPins(t)
	registry, err := loadPinned(definitionsDir, definitionSchema, pinned)
	if err != nil {
		t.Fatalf("load the pinned definitions: %v", err)
	}
	if registry.Len() != len(pinned.Definitions) {
		t.Fatalf("definitions = %d, want the %d the distribution pins", registry.Len(), len(pinned.Definitions))
	}
	if _, found := registry.Lookup(definition.Identity{ID: definitionIdentity, Major: definition.SupportedMajor}); !found {
		t.Fatalf("the registry does not carry the pinned %s", definitionIdentity)
	}
}

func TestADefinitionFileOnDiskThatTheDistributionDoesNotPinIsNotLoaded(t *testing.T) {
	dir := t.TempDir()
	copyDocument(t, definitionSchema, filepath.Join(dir, "definition.schema.json"))
	copyDocument(t, zookeeperDocument, filepath.Join(dir, "zookeeper.json"))
	copyTemplates(t, dir)

	document := decodeDocument(t, documentSource(t, zookeeperDocument))
	document["id"] = "hdfs"
	writeDocument(t, filepath.Join(dir, "hdfs.json"), encodeDocument(t, document))

	registry, err := loadPinned(dir, filepath.Join(dir, "definition.schema.json"), pinnedManifest(pinOf(t, dir, definitionIdentity)))
	if err != nil {
		t.Fatalf("load the pinned definitions: %v", err)
	}
	if registry.Len() != 1 {
		t.Fatalf("definitions = %d, want the unpinned file ignored", registry.Len())
	}
	if _, found := registry.Lookup(definition.Identity{ID: "hdfs", Major: definition.SupportedMajor}); found {
		t.Fatal("the registry loaded a definition the distribution does not pin")
	}
}

func TestEveryShippedDefinitionFileIsPinnedByTheDistribution(t *testing.T) {
	pinned := shippedPins(t)

	names, err := os.ReadDir(definitionsDir)
	if err != nil {
		t.Fatalf("read %s: %v", definitionsDir, err)
	}
	for _, entry := range names {
		name := entry.Name()
		if entry.IsDir() || filepath.Ext(name) != ".json" || name == "definition.schema.json" || name == syntheticDefinitionFile {
			continue
		}
		id := name[:len(name)-len(".json")]
		pin, declared := pinned.Definition(id)
		if !declared {
			t.Fatalf("%s carries %s, which the distribution manifest does not pin", definitionsDir, name)
		}
		if pin.Major != definition.SupportedMajor {
			t.Fatalf("%s is pinned at major %d and the Manager implements major %d", name, pin.Major, definition.SupportedMajor)
		}
	}
	if len(pinned.Definitions) == 0 {
		t.Fatal("the distribution manifest pins no definition")
	}
}

func TestEveryPinnedDefinitionHasAShippedDocumentThatReproducesItsPin(t *testing.T) {
	registry, err := loadPinned(definitionsDir, definitionSchema, shippedPins(t))
	if err != nil {
		t.Fatalf("load the pinned definitions: %v", err)
	}
	if registry.Len() != len(shippedPins(t).Definitions) {
		t.Fatalf("definitions = %d, want every pinned document loaded", registry.Len())
	}
}

func TestAPinnedDefinitionDocumentThatDoesNotReproduceItsPinIsRefused(t *testing.T) {
	dir := t.TempDir()
	copyDocument(t, definitionSchema, filepath.Join(dir, "definition.schema.json"))
	copyDocument(t, zookeeperDocument, filepath.Join(dir, "zookeeper.json"))
	copyTemplates(t, dir)

	pin := pinOf(t, dir, definitionIdentity)
	pin.Document = digestOf([]byte("{}\n"))

	registry, err := loadPinned(dir, filepath.Join(dir, "definition.schema.json"), pinnedManifest(pin))
	if registry.Len() != 0 {
		t.Fatalf("the registry carries %d definitions after a refused document", registry.Len())
	}
	var refusal *distribution.Refusal
	if !errors.As(err, &refusal) || refusal.Code != distribution.CodeDigestMismatch {
		t.Fatalf("refusal = %v, want the digest mismatch the distribution verifies", err)
	}
}

func TestAPinnedDefinitionTheDirectoryDoesNotCarryIsRefused(t *testing.T) {
	dir := t.TempDir()
	copyDocument(t, definitionSchema, filepath.Join(dir, "definition.schema.json"))
	copyDocument(t, zookeeperDocument, filepath.Join(dir, "zookeeper.json"))
	copyTemplates(t, dir)

	pin := pinOf(t, dir, definitionIdentity)
	pin.ID = "hdfs"

	_, err := loadPinned(dir, filepath.Join(dir, "definition.schema.json"), pinnedManifest(pin))
	refusal := asDefinitionRefusal(t, err)
	if refusal.Code != definition.CodeDocumentMissing || refusal.Definition != "hdfs" || refusal.Field != "hdfs.json" {
		t.Fatalf("refusal = %+v, want the pinned document named missing", refusal)
	}
	if refusal.Params[definition.ParamRequired] != "1" {
		t.Fatalf("params = %v, want the pinned major", refusal.Params)
	}
}

func TestAPinnedDefinitionWhoseDocumentCarriesAnotherIdentityIsRefused(t *testing.T) {
	dir := t.TempDir()
	copyDocument(t, definitionSchema, filepath.Join(dir, "definition.schema.json"))
	copyDocument(t, zookeeperDocument, filepath.Join(dir, definitionIdentity+".json"))
	copyTemplates(t, dir)

	pin := pinOf(t, dir, definitionIdentity)
	pin.Major = definition.SupportedMajor + 1

	_, err := loadPinned(dir, filepath.Join(dir, "definition.schema.json"), pinnedManifest(pin))
	refusal := asDefinitionRefusal(t, err)
	if refusal.Code != definition.CodePinMismatch || refusal.Definition != definitionIdentity || refusal.Field != "schema_version" {
		t.Fatalf("refusal = %+v, want the pin and the document's major named", refusal)
	}
	if refusal.Params[definition.ParamRequired] != "2" || refusal.Params[definition.ParamPresent] != "1" {
		t.Fatalf("params = %v, want the required and the present major", refusal.Params)
	}
}

func TestAPinnedDefinitionWhoseAdapterDisagreesWithThePinIsRefused(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(pin *definition.Pin)
		field    string
		required string
		present  string
	}{
		{
			name:     "the pin names another adapter",
			mutate:   func(pin *definition.Pin) { pin.Adapter.ID = "zookeeper-v2" },
			field:    "adapter.id",
			required: "zookeeper-v2",
			present:  "zookeeper",
		},
		{
			name:     "the pin names another adapter major",
			mutate:   func(pin *definition.Pin) { pin.Adapter.Major = 2 },
			field:    "adapter.major",
			required: "2",
			present:  "1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			copyDocument(t, definitionSchema, filepath.Join(dir, "definition.schema.json"))
			copyDocument(t, zookeeperDocument, filepath.Join(dir, definitionIdentity+".json"))
			copyTemplates(t, dir)

			pin := pinOf(t, dir, definitionIdentity)
			tc.mutate(&pin)

			_, err := loadPinned(dir, filepath.Join(dir, "definition.schema.json"), pinnedManifest(pin))
			refusal := asDefinitionRefusal(t, err)
			if refusal.Code != definition.CodeAdapterPinMismatch || refusal.Definition != definitionIdentity || refusal.Field != tc.field {
				t.Fatalf("refusal = %+v, want the pinned pair named", refusal)
			}
			if refusal.Params[definition.ParamRequired] != tc.required || refusal.Params[definition.ParamPresent] != tc.present {
				t.Fatalf("params = %v, want required %s and present %s", refusal.Params, tc.required, tc.present)
			}
		})
	}
}

func TestAPinnedLoadWithoutAPinRefusesEveryDefinition(t *testing.T) {
	registry, err := loadPinned(definitionsDir, definitionSchema, distribution.Manifest{})
	refusal := asDefinitionRefusal(t, err)
	if refusal.Code != definition.CodeNoDefinitions {
		t.Fatalf("refusal = %+v, want %s", refusal, definition.CodeNoDefinitions)
	}
	if registry.Len() != 0 {
		t.Fatalf("the registry carries %d definitions with no pin", registry.Len())
	}
}
