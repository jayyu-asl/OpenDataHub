package distribution_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

const (
	zookeeperDefinitionPath   = "../../contracts/definitions/zookeeper.json"
	zookeeperDefinitionDigest = "sha256:a278c3fe501cf9db3018b81cf00bcdd4bca6b5b6e407398491a8d978cfc8ef91"
)

func pinnedDefinitionPin(t *testing.T, document map[string]any) map[string]any {
	t.Helper()

	for _, entry := range document["definitions"].([]any) {
		pin := entry.(map[string]any)
		if pin["id"] == "zookeeper" {
			return pin
		}
	}
	t.Fatalf("the pinned distribution names no zookeeper definition")
	return nil
}

func TestThePinnedDistributionPairsEveryShippedDefinitionWithItsAdapter(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	if len(manifest.Definitions) == 0 {
		t.Fatal("the distribution pins no definition")
	}

	pin, declared := manifest.Definition("zookeeper")
	if !declared {
		t.Fatalf("the distribution pins no zookeeper definition: %+v", manifest.Definitions)
	}
	if pin.Major != 1 {
		t.Fatalf("major = %d, want the definition major 1", pin.Major)
	}
	if pin.Adapter.ID != "zookeeper" || pin.Adapter.Major != 1 {
		t.Fatalf("adapter = %+v, want zookeeper@1", pin.Adapter)
	}
	if pin.Document != zookeeperDefinitionDigest {
		t.Fatalf("document = %s, want the shipped definition's digest %s", pin.Document, zookeeperDefinitionDigest)
	}
}

func TestThePinnedDefinitionDocumentReproducesItsPin(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	source, err := os.ReadFile(zookeeperDefinitionPath)
	if err != nil {
		t.Fatalf("read the shipped definition: %v", err)
	}

	if err := manifest.VerifyDocuments([]distribution.PlacedDocument{{ID: "zookeeper", Content: source}}); err != nil {
		t.Fatalf("the pinned definition document does not verify: %v", err)
	}
}

func TestADefinitionDocumentThatDoesNotReproduceItsPinIsRefused(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}

	err = manifest.VerifyDocument("zookeeper", []byte("{\"schema_version\": 1}\n"))
	requireRefusal(t, err, distribution.CodeDigestMismatch)
}

func TestTheDistributionRefusesToPinOneDefinitionTwice(t *testing.T) {
	document := pinnedDistribution(t)
	definitions := document["definitions"].([]any)
	document["definitions"] = append(definitions, definitions[0])

	_, err := distribution.Parse(encode(t, document), schemaSource(t))
	requireRefusal(t, err, distribution.CodeIdentityImmutable)
}

func TestTheDistributionRefusesADefinitionDocumentItAlsoPlaces(t *testing.T) {
	document := pinnedDistribution(t)
	document["placed_documents"] = append(document["placed_documents"].([]any), map[string]any{
		"id":     "zookeeper",
		"digest": zookeeperDefinitionDigest,
	})

	_, err := distribution.Parse(encode(t, document), schemaSource(t))
	requireRefusal(t, err, distribution.CodeIdentityImmutable)
}

func TestTheDistributionRefusesADefinitionDocumentWhoseDigestIsNotASha256(t *testing.T) {
	document := pinnedDistribution(t)
	pinnedDefinitionPin(t, document)["document"] = "zookeeper.json"

	_, err := distribution.Parse(encode(t, document), schemaSource(t))
	requireRefusal(t, err, distribution.CodeSchema)
}

func TestTheDistributionRefusesADefinitionAtNoMajor(t *testing.T) {
	document := pinnedDistribution(t)
	pinnedDefinitionPin(t, document)["major"] = 0

	if err := validate(t, document); err == nil {
		t.Fatal("the published schema accepted a definition at no major")
	}
}

func TestTheDistributionRefusesADefinitionPinnedWithoutAnAdapter(t *testing.T) {
	document := pinnedDistribution(t)
	delete(pinnedDefinitionPin(t, document), "adapter")

	if err := validate(t, document); err == nil {
		t.Fatal("the published schema accepted a definition pinned to no adapter")
	}
}

func TestTheDistributionRefusesASetOfDefinitionsThatIsEmpty(t *testing.T) {
	document := pinnedDistribution(t)
	document["definitions"] = []any{}

	if err := validate(t, document); err == nil {
		t.Fatal("the published schema accepted a distribution that pins no definition")
	}
}

func TestTheDistributionRefusesADistributionThatPinsNoDefinitionAtAll(t *testing.T) {
	document := pinnedDistribution(t)
	delete(document, "definitions")

	if err := validate(t, document); err == nil {
		t.Fatal("the published schema accepted a distribution that names no definition")
	}
}

func encode(t *testing.T, document map[string]any) []byte {
	t.Helper()

	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the mutated distribution: %v", err)
	}
	return body
}
