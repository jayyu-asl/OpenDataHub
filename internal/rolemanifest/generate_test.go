package rolemanifest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	repositoryRoot         = "../.."
	definitionsDirectory   = "../../contracts/definitions"
	definitionSchemaPath   = "../../contracts/definitions/definition.schema.json"
	platformDocumentPath   = "../../contracts/roles/platform.json"
	starterSetRelativePath = "contracts/roles/starter-set.json"
)

func shippedDefinitions(t *testing.T) []definition.Definition {
	t.Helper()

	registry, err := definition.LoadAll(definitionsDirectory, definitionSchemaPath)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	return registry.All()
}

func platformDocument(t *testing.T) rolemanifest.Platform {
	t.Helper()

	source, err := os.ReadFile(platformDocumentPath)
	if err != nil {
		t.Fatalf("read the platform document: %v", err)
	}
	platform, err := rolemanifest.ParsePlatform(source)
	if err != nil {
		t.Fatalf("parse the platform document: %v", err)
	}
	return platform
}

func generatedManifest(t *testing.T, definitions []definition.Definition) rolemanifest.Manifest {
	t.Helper()

	manifest, err := rolemanifest.Generate(definitions, platformDocument(t))
	if err != nil {
		t.Fatalf("generate the role manifest: %v", err)
	}
	return manifest
}

func generatedSource(t *testing.T, definitions []definition.Definition) []byte {
	t.Helper()

	source, err := rolemanifest.Marshal(generatedManifest(t, definitions))
	if err != nil {
		t.Fatalf("marshal the generated manifest: %v", err)
	}
	return source
}

func checkedInStarterSet(t *testing.T) []byte {
	t.Helper()

	source, err := os.ReadFile(starterSetPath)
	if err != nil {
		t.Fatalf("read the checked-in starter set: %v", err)
	}
	return source
}

func familyOf(t *testing.T, manifest rolemanifest.Manifest, name string) rolemanifest.Family {
	t.Helper()

	for _, candidate := range manifest.Families {
		if candidate.Family == name {
			return candidate
		}
	}
	t.Fatalf("the generated manifest declares no %s family", name)
	return rolemanifest.Family{}
}

func TestTheCheckedInStarterSetIsTheGeneratedDocument(t *testing.T) {
	source, err := rolemanifest.Source(repositoryRoot)
	if err != nil {
		t.Fatalf("generate the starter set: %v", err)
	}

	checkedIn := checkedInStarterSet(t)
	if !bytes.Equal(source, checkedIn) {
		t.Fatalf("%s is not what the definitions and the platform document generate: run go run ./cmd/rolemanifest-gen\n--- generated\n%s",
			starterSetRelativePath, firstDifference(source, checkedIn))
	}
}

func TestTheGeneratedDocumentSatisfiesThePublishedSchema(t *testing.T) {
	source := generatedSource(t, shippedDefinitions(t))

	if _, err := rolemanifest.Parse(source, schemaSource(t)); err != nil {
		t.Fatalf("the generated document does not load: %v", err)
	}
}

func TestOneDefinitionBecomesOneFamily(t *testing.T) {
	definitions := shippedDefinitions(t)
	manifest := generatedManifest(t, definitions)

	if len(manifest.Families) != len(definitions) {
		t.Fatalf("generated %d families for %d definitions", len(manifest.Families), len(definitions))
	}

	identifiers := make([]string, 0, len(definitions))
	for _, declared := range definitions {
		identifiers = append(identifiers, declared.ID)
	}
	sort.Strings(identifiers)
	for index, identifier := range identifiers {
		if manifest.Families[index].Family != identifier {
			t.Fatalf("family %d = %q, want %q", index, manifest.Families[index].Family, identifier)
		}
	}

	hdfs := familyOf(t, manifest, "hdfs")
	if hdfs.Account != "odh-hdfs" || hdfs.Group != "odh-hdfs" || !hdfs.HomeRequired || hdfs.Artifact != "hadoop" {
		t.Fatalf("the hdfs family = %+v", hdfs)
	}
	if len(hdfs.Packages) != 1 || hdfs.Packages[0] != "hadoop" {
		t.Fatalf("the hdfs packages = %v", hdfs.Packages)
	}
	roles := make([]string, 0, len(hdfs.Roles))
	for _, declared := range hdfs.Roles {
		roles = append(roles, declared.Role+"/"+declared.Instances.Kind+"/"+strings.Join(declared.Instances.Values, ","))
	}
	want := []string{"namenode/fixed/nn1,nn2", "journalnode/fixed/jn1,jn2,jn3", "datanode/variable/"}
	if strings.Join(roles, " ") != strings.Join(want, " ") {
		t.Fatalf("the hdfs roles = %v, want %v", roles, want)
	}
}

func TestTheInstanceVocabularyIsTheUnionOfTheFixedInstances(t *testing.T) {
	manifest := generatedManifest(t, shippedDefinitions(t))

	vocabulary := append([]string(nil), manifest.InstanceVocabulary...)
	sort.Strings(vocabulary)
	want := []string{"af-sch1", "af-sch2", "hms1", "hms2", "jn1", "jn2", "jn3", "nn1", "nn2", "rm1", "rm2", "rng1", "rng2", "zk1", "zk2", "zk3"}
	if strings.Join(vocabulary, ",") != strings.Join(want, ",") {
		t.Fatalf("instance vocabulary = %v, want %v", vocabulary, want)
	}
}

func TestEveryVariableCountRoleCarriesItsWildcardPositionAndThePlatformDocumentNamesNone(t *testing.T) {
	platform := platformDocument(t)
	for _, wildcard := range platform.Wildcards {
		if wildcard.Position == rolemanifest.PositionVariableCountRoleUnit {
			t.Fatalf("the platform document names a component role: %+v", wildcard)
		}
	}

	manifest := generatedManifest(t, shippedDefinitions(t))
	derived := []string{}
	for _, wildcard := range manifest.Wildcards {
		if wildcard.Position == rolemanifest.PositionVariableCountRoleUnit {
			derived = append(derived, wildcard.Role)
		}
	}
	sort.Strings(derived)
	want := []string{"datanode", "nodemanager", "trino-worker"}
	if strings.Join(derived, ",") != strings.Join(want, ",") {
		t.Fatalf("variable-count wildcards = %v, want %v", derived, want)
	}
	if len(manifest.Wildcards) != len(want)+len(platform.Wildcards) {
		t.Fatalf("wildcards = %+v, want the derived positions and the platform ones", manifest.Wildcards)
	}
}

func TestANativeActionIsGeneratedFromItsDeclaredActuator(t *testing.T) {
	manifest := generatedManifest(t, shippedDefinitions(t))

	if len(manifest.NativeActions) != 8 {
		t.Fatalf("native actions = %d, want the seven hdfs and yarn actions and the ZooKeeper one", len(manifest.NativeActions))
	}

	snapshot, declared := manifest.NativeAction("zookeeper-setquota")
	if !declared {
		t.Fatal("the generated manifest declares no zookeeper-setquota action")
	}
	want := rolemanifest.NativeAction{
		ID:         "zookeeper-setquota",
		Family:     "zookeeper",
		Role:       "zookeeper-voter",
		Instances:  []string{"zk1", "zk2", "zk3"},
		Account:    "odh-zookeeper",
		Artifact:   "zookeeper",
		Executable: "bin/zkCli.sh",
		Arguments:  []string{"-server", "127.0.0.1:2181", "setquota", "-n", "1000", "/zookeeper"},
		EffectNote: "Sets the quota on the /zookeeper node of the addressed voter through its actuator unit, which addresses the literal 127.0.0.1:2181; admitted only while the rendered clientPort is 2181.",
	}
	if snapshot.ID != want.ID || snapshot.Family != want.Family || snapshot.Role != want.Role || snapshot.Account != want.Account ||
		snapshot.Artifact != want.Artifact || snapshot.Executable != want.Executable || snapshot.EffectNote != want.EffectNote ||
		strings.Join(snapshot.Instances, ",") != strings.Join(want.Instances, ",") ||
		strings.Join(snapshot.Arguments, " ") != strings.Join(want.Arguments, " ") {
		t.Fatalf("the zookeeper-setquota action = %+v, want %+v", snapshot, want)
	}

	transition, declared := manifest.NativeAction("namenode-transition-to-active")
	if !declared {
		t.Fatal("the generated manifest declares no namenode-transition-to-active action")
	}
	if transition.Executable != "bin/hdfs" || strings.Join(transition.Arguments, " ") != "haadmin -transitionToActive {instance}" {
		t.Fatalf("the namenode transition action = %+v", transition)
	}
	if transition.Account != "odh-hdfs" || transition.Artifact != "hadoop" {
		t.Fatalf("the namenode transition action runs as %s on %s", transition.Account, transition.Artifact)
	}
}

func TestOnlyZooKeeperCarriesDeclaredUnitsConfigurationFilesAndPrivileges(t *testing.T) {
	manifest := generatedManifest(t, shippedDefinitions(t))

	for _, family := range manifest.Families {
		for _, role := range family.Roles {
			declared := len(role.Units) != 0 || len(role.ConfigurationFiles) != 0 || len(role.Privileges) != 0
			if family.Family != "zookeeper" && declared {
				t.Fatalf("the %s family role %s declares sections the shipped manifest does not carry", family.Family, role.Role)
			}
		}
	}

	zookeeper := familyOf(t, manifest, "zookeeper")
	if len(zookeeper.Roles) != 1 {
		t.Fatalf("the zookeeper family carries %d roles", len(zookeeper.Roles))
	}
	voter := zookeeper.Roles[0]
	if len(voter.Units) != 3 {
		t.Fatalf("the zookeeper-voter units = %+v, want one literal unit per voter", voter.Units)
	}
	for _, unit := range voter.Units {
		if unit.User != "odh-zookeeper" {
			t.Fatalf("the unit %s runs as %q", unit.Name, unit.User)
		}
		if !strings.HasPrefix(unit.ExecStart, "{payload}/bin/zkServer.sh ") {
			t.Fatalf("the unit %s runs %q", unit.Name, unit.ExecStart)
		}
	}
	if len(voter.ConfigurationFiles) != 1 || voter.ConfigurationFiles[0].Path != "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg" {
		t.Fatalf("the zookeeper-voter configuration files = %+v", voter.ConfigurationFiles)
	}
	if len(voter.Privileges) != 11 {
		t.Fatalf("the zookeeper-voter declares %d privileges, want the definition's eleven", len(voter.Privileges))
	}
}

func TestADefinitionWhoseRolesDisagreeOnTheAccountIsRefused(t *testing.T) {
	definitions := shippedDefinitions(t)
	for index := range definitions {
		if definitions[index].ID != "hdfs" {
			continue
		}
		definitions[index].Roles[1].Account.Name = "odh-journal"
	}

	_, err := rolemanifest.Generate(definitions, platformDocument(t))
	requireGenerationRefusal(t, err, "hdfs")
}

func TestAnActuatorThatRunsAsAnotherAccountIsRefused(t *testing.T) {
	definitions := shippedDefinitions(t)
	for index := range definitions {
		if definitions[index].ID != "hdfs" {
			continue
		}
		definitions[index].Roles[0].Actions[0].Actuator.User = "odh-agent"
	}

	_, err := rolemanifest.Generate(definitions, platformDocument(t))
	requireGenerationRefusal(t, err, "hdfs")
}

func TestAPlacedManifestThatDisagreesWithItsDefinitionsIsRefused(t *testing.T) {
	definitions := shippedDefinitions(t)
	generated := generatedManifest(t, definitions)

	if err := rolemanifest.Verify(checkedInStarterSet(t), generated); err != nil {
		t.Fatalf("the checked-in starter set disagrees with its definitions: %v", err)
	}

	var document map[string]any
	if err := json.Unmarshal(checkedInStarterSet(t), &document); err != nil {
		t.Fatalf("decode the starter set: %v", err)
	}
	families := document["families"].([]any)
	first := families[0].(map[string]any)
	name := first["family"].(string)
	first["account"] = "odh-elsewhere"
	placed, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the tampered manifest: %v", err)
	}

	err = rolemanifest.Verify(placed, generated)
	if err == nil {
		t.Fatal("a placed manifest that disagrees with its definitions was admitted")
	}
	if !strings.Contains(err.Error(), "definition "+name) || !strings.Contains(err.Error(), "families[0].account") {
		t.Fatalf("refusal = %q, want the definition %s and the field families[0].account named", err.Error(), name)
	}
}

func requireGenerationRefusal(t *testing.T, err error, definition string) {
	t.Helper()

	if err == nil {
		t.Fatalf("the generator admitted a definition that disagrees with itself")
	}
	var refusal *rolemanifest.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("refusal is not a rolemanifest.Refusal: %v", err)
	}
	if !strings.Contains(refusal.Detail, definition) {
		t.Fatalf("refusal = %v, want the definition %q named", err, definition)
	}
}

func firstDifference(generated, checkedIn []byte) string {
	generatedLines := strings.Split(string(generated), "\n")
	checkedInLines := strings.Split(string(checkedIn), "\n")
	for index := 0; index < len(generatedLines) && index < len(checkedInLines); index++ {
		if generatedLines[index] != checkedInLines[index] {
			return "line " + itoa(index+1) + ": generated " + generatedLines[index] + " checked in " + checkedInLines[index]
		}
	}
	return "the documents differ in length: generated " + itoa(len(generatedLines)) + " checked in " + itoa(len(checkedInLines))
}

func itoa(value int) string {
	return strconv.Itoa(value)
}
