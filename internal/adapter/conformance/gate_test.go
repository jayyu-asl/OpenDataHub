package conformance

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/synthetic"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

const (
	shippedDefinitions   = "../../../contracts/definitions"
	definitionSchema     = "../../../contracts/definitions/definition.schema.json"
	distributionManifest = "../../../contracts/distribution/distribution-manifest.json"
	distributionSchema   = "../../../contracts/distribution/distribution-manifest.schema.json"
	syntheticDirectory   = "../synthetic/testdata"
	payloadPlaceholder   = "{payload}"
)

func loadedDefinitions(t *testing.T, directory string) definition.Registry {
	t.Helper()

	registry, err := definition.LoadAll(directory, definitionSchema)
	if err != nil {
		t.Fatalf("load the definitions in %s: %v", directory, err)
	}
	return registry
}

func loadedDistribution(t *testing.T) distribution.Manifest {
	t.Helper()

	pinned, err := distribution.Load(distributionManifest, distributionSchema)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	if len(pinned.DefinitionPins()) == 0 {
		t.Fatal("the pinned distribution pairs no definition with an adapter")
	}
	return pinned
}

type scriptedPoint struct {
	synthetic.LocalTarget
	root string
}

func newScriptedPoint(t *testing.T) scriptedPoint {
	t.Helper()

	root := t.TempDir()
	script := filepath.Join(root, "payload", synthetic.Executable)
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatalf("create the scripted payload: %v", err)
	}
	source, err := os.ReadFile(filepath.Join(syntheticDirectory, "component.sh"))
	if err != nil {
		t.Fatalf("read the scripted component: %v", err)
	}
	if err := os.WriteFile(script, source, 0o755); err != nil {
		t.Fatalf("place the scripted component: %v", err)
	}
	return scriptedPoint{root: root}
}

func (p scriptedPoint) Substrate() string {
	return SubstrateScripted
}

func (p scriptedPoint) Desired(role, instance string, variant int) map[string]string {
	return map[string]string{"listen": []string{"18080", "18081"}[variant]}
}

func (p scriptedPoint) Start(ctx context.Context, declaration definition.Definition, role definition.Role, instance string) error {
	argv := strings.Fields(strings.ReplaceAll(role.Units[0].ExecStart, payloadPlaceholder, p.root+"/payload"))
	_, err := p.Run(ctx, argv, nil)
	return err
}

type fixedPoint struct {
	selected    adapter.Adapter
	declaration definition.Definition
	target      adapter.Target
}

func fixedPoints(t *testing.T) map[definition.Identity]fixedPoint {
	t.Helper()

	scripted := loadedDefinitions(t, syntheticDirectory)
	syntheticDeclaration, declared := scripted.Lookup(synthetic.Identity())
	if !declared {
		t.Fatalf("the scripted definitions carry no %s", synthetic.Identity())
	}
	point := newScriptedPoint(t)

	zookeeper := newZookeeperPoint(t, loadedDefinitions(t, shippedDefinitions))

	return map[definition.Identity]fixedPoint{
		synthetic.Identity(): {
			selected:    synthetic.New(synthetic.Options{Root: point.root + "/payload"}),
			declaration: syntheticDeclaration,
			target:      point,
		},
		zookeeperIdentity: {
			selected:    zookeeper.adapter,
			declaration: zookeeper.declaration,
			target:      zookeeper,
		},
	}
}

func TestEveryPinnedDefinitionIsGatedByAnAdapterThatPassesTheSuite(t *testing.T) {
	pinned := loadedDistribution(t)
	points := fixedPoints(t)

	gated := make([]string, 0, len(points))
	for identity, fixed := range points {
		t.Run(identity.String(), func(t *testing.T) {
			Run(t, fixed.selected, fixed.declaration, fixed.target)
			substrate := substrateOf(t, fixed.target)
			if identity == zookeeperIdentity && substrate != SubstrateContainer {
				t.Fatalf("the ZooKeeper fixed point ran on the %s substrate, want the container one", substrate)
			}
			if identity == synthetic.Identity() && substrate != SubstrateScripted {
				t.Fatalf("the synthetic fixed point ran on the %s substrate, want the scripted one", substrate)
			}
			t.Logf("pair=%s adapter=%s substrate=%s verdict=passed rules=10", identity, fixed.selected.Identity(), substrate)
		})
		gated = append(gated, identity.String())
	}

	refused := make([]string, 0, len(pinned.DefinitionPins()))
	for _, pin := range pinned.DefinitionPins() {
		paired := definition.Identity{ID: pin.Adapter.ID, Major: pin.Adapter.Major}
		if _, compiled := points[paired]; !compiled {
			refused = append(refused, definition.Identity{ID: pin.ID, Major: pin.Major}.String())
			t.Logf("pair=%s@%d adapter=%s verdict=refused reason=no_compiled_adapter", pin.ID, pin.Major, paired)
			continue
		}
		proved := false
		for _, identity := range gated {
			proved = proved || identity == paired.String()
		}
		if !proved {
			t.Fatalf("the pinned pair %s@%d has the adapter %s but the build did not prove it", pin.ID, pin.Major, paired)
		}
	}

	sort.Strings(gated)
	sort.Strings(refused)
	want := []string{"airflow@1", "hdfs@1", "hive@1", "ranger@1", "trino@1", "yarn@1"}
	if !reflect.DeepEqual(refused, want) {
		t.Fatalf("the pinned definitions without a compiled adapter are %v, want the six the build does not compile", refused)
	}
	if !reflect.DeepEqual(gated, []string{"synthetic@1", "zookeeper@1"}) {
		t.Fatalf("the gate proved %v, want the synthetic and the ZooKeeper fixed point", gated)
	}
	t.Logf("gated=%v refused=%v", gated, refused)
}

func substrateOf(t *testing.T, target adapter.Target) string {
	t.Helper()

	fixture, supplied := target.(Fixture)
	if !supplied {
		t.Fatalf("the target %T supplies no fixture", target)
	}
	return fixture.Substrate()
}
