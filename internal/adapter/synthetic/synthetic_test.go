package synthetic_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/synthetic"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

const (
	definitionDirectory = "testdata"
	definitionSchema    = "../../../contracts/definitions/definition.schema.json"
	role                = "synthetic-worker"
)

type host struct {
	root string
}

func newHost(t *testing.T) *host {
	t.Helper()

	root := t.TempDir()
	script := filepath.Join(root, "payload", synthetic.Executable)
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatalf("create the payload directory: %v", err)
	}
	source, err := os.ReadFile(filepath.Join("testdata", "component.sh"))
	if err != nil {
		t.Fatalf("read the scripted component: %v", err)
	}
	if err := os.WriteFile(script, source, 0o755); err != nil {
		t.Fatalf("place the scripted component: %v", err)
	}
	return &host{root: root}
}

func (h *host) adapter() *synthetic.Adapter {
	return synthetic.New(synthetic.Options{Root: filepath.Join(h.root, "payload")})
}

func loadedDefinition(t *testing.T) definition.Definition {
	t.Helper()

	registry, err := definition.LoadAll(definitionDirectory, definitionSchema)
	if err != nil {
		t.Fatalf("load the synthetic definition: %v", err)
	}
	found, declared := registry.Lookup(synthetic.Identity())
	if !declared {
		t.Fatalf("the synthetic definition is not loaded at %s", synthetic.Identity())
	}
	return found
}

func TestTheSyntheticDefinitionIsValidAtMajorOne(t *testing.T) {
	declaration := loadedDefinition(t)

	if declaration.Identity() != synthetic.Identity() || declaration.ID != synthetic.ID {
		t.Fatalf("identity = %s, want the synthetic definition", declaration.Identity())
	}
	worker, declared := declaration.Role(role)
	if !declared {
		t.Fatalf("the definition declares no role %q", role)
	}
	adapterRegistry, err := adapter.NewRegistry(newHost(t).adapter())
	if err != nil {
		t.Fatalf("register the synthetic adapter: %v", err)
	}
	selected, err := adapterRegistry.Select(declaration.Identity())
	if err != nil {
		t.Fatalf("select the synthetic adapter: %v", err)
	}
	if len(selected.Actions()) != len(adapter.Operations()) {
		t.Fatalf("the adapter declares %d actions, want one per lifecycle operation", len(selected.Actions()))
	}
	if worker.Configuration.EffectiveProbe != "synthetic_serving" {
		t.Fatalf("effective probe = %q, want the declared serving probe", worker.Configuration.EffectiveProbe)
	}
	if len(worker.HA) == 0 {
		t.Fatal("the definition declares no recovery prerequisite")
	}
}

func TestTheSyntheticComponentIsNeverShipped(t *testing.T) {
	shipped, err := definition.LoadAll("../../../contracts/definitions", definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	if _, declared := shipped.Lookup(synthetic.Identity()); declared {
		t.Fatalf("the shipped definitions carry %s", synthetic.Identity())
	}

	manifest, err := os.ReadFile("../../../contracts/distribution/distribution-manifest.json")
	if err != nil {
		t.Fatalf("read the distribution manifest: %v", err)
	}
	if bytes.Contains(manifest, []byte("\""+synthetic.ID+"\"")) {
		t.Fatal("the distribution manifest names the synthetic component")
	}
}
