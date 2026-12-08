package configuration_test

import (
	"fmt"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

const (
	definitionsDir   = "../../contracts/definitions"
	definitionSchema = "../../contracts/definitions/definition.schema.json"
	zookeeperRole    = "zookeeper-voter"
	syntheticRole    = "synthetic-worker"
	syntheticConfig  = "templates/synthetic/worker.conf"
)

const syntheticTemplate = `port=2181
memoryMB=1024
mode=strict
dataDir=/var/lib/synthetic
enabled=true
label=worker
truststore={synthetic.truststore}
`

func zookeeper(t *testing.T) (definition.Definition, definition.Role, configuration.Templates) {
	t.Helper()

	registry, err := definition.LoadAll(definitionsDir, definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	loaded, err := registry.Select(definition.Identity{ID: "zookeeper", Major: definition.SupportedMajor})
	if err != nil {
		t.Fatalf("select the ZooKeeper definition: %v", err)
	}
	role, declared := loaded.Role(zookeeperRole)
	if !declared {
		t.Fatalf("the ZooKeeper definition declares no %s", zookeeperRole)
	}
	templates, err := configuration.LoadTemplates(definitionsDir, role)
	if err != nil {
		t.Fatalf("load the ZooKeeper templates: %v", err)
	}
	return loaded, role, templates
}

func synthetic() (definition.Role, configuration.Templates) {
	portMin, portMax := 1.0, 65535.0
	memoryMax := 65536.0
	role := definition.Role{
		Role:      syntheticRole,
		Authority: definition.AuthorityDataPlane,
		Instances: definition.Instances{Kind: definition.InstancesVariable, Wildcard: "W1"},
		Configuration: definition.Configuration{
			Files: []definition.ConfigurationFile{{
				Path:     "/etc/synthetic/synthetic-worker/worker.conf",
				Mode:     "0644",
				Owner:    "root",
				Group:    "root",
				Template: syntheticConfig,
			}},
			Surface: []definition.SurfaceKey{
				{Key: "port", Type: configuration.TypeInt, Min: &portMin, Max: &portMax, Required: true},
				{Key: "memoryMB", Type: configuration.TypeInt, Max: &memoryMax},
				{Key: "mode", Type: configuration.TypeEnum, Values: []string{"strict", "lenient"}, Required: true},
				{Key: "dataDir", Type: configuration.TypePath, Required: true},
				{Key: "enabled", Type: configuration.TypeBool, Required: true},
				{Key: "label", Type: configuration.TypeString},
				{Key: "truststore", Type: configuration.TypeSecretRef},
			},
			Constraints: []definition.Constraint{
				{Kind: configuration.ConstraintDistinctOnSharedHost, Keys: []string{"port"}},
			},
		},
	}
	return role, configuration.Templates{syntheticConfig: syntheticTemplate}
}

func zookeeperBaseline() map[string]string {
	return map[string]string{
		"clientPort": "2181",
		"tickTime":   "2000",
		"dataDir":    "/var/lib/zookeeper",
		"initLimit":  "10",
		"syncLimit":  "5",
	}
}

func syntheticBaseline() map[string]string {
	return map[string]string{
		"port":    "2181",
		"mode":    "strict",
		"dataDir": "/var/lib/synthetic",
		"enabled": "true",
	}
}

func placed(prefix string, hosts ...string) []configuration.Instance {
	instances := make([]configuration.Instance, 0, len(hosts))
	for index, host := range hosts {
		instances = append(instances, configuration.Instance{
			Instance: fmt.Sprintf("%s%d", prefix, index+1),
			Host:     host,
		})
	}
	return instances
}

func requireReason(t *testing.T, refusal *configuration.Refusal, reason string) {
	t.Helper()

	if refusal == nil {
		t.Fatalf("no refusal, want %s", reason)
	}
	if refusal.Reason != reason {
		t.Fatalf("reason = %q, want %q (%s)", refusal.Reason, reason, refusal.Error())
	}
}

func TestAPortOutsideItsRangeIsRefusedAtEntryAndAgainAtPlanTime(t *testing.T) {
	_, role, templates := zookeeper(t)
	instances := placed("zk", "host-a.example", "host-b.example", "host-c.example")
	baseline := zookeeperBaseline()
	baseline["clientPort"] = "70000"
	values := configuration.Values{Baseline: baseline}

	requireReason(t, configuration.ValidateEntry(role, templates, configuration.LayerBaseline, "", baseline), configuration.ReasonValueOutOfRange)

	_, refusal := configuration.Compute(role, templates, instances, configuration.Values{}, values)
	requireReason(t, refusal, configuration.ReasonValueOutOfRange)
	if refusal.Key != "clientPort" {
		t.Fatalf("refusal key = %q, want clientPort", refusal.Key)
	}
}

func TestAMemoryValueTheHostCannotGiveIsRefusedAtEntryAndAgainAtPlanTime(t *testing.T) {
	role, templates := synthetic()
	instances := placed(syntheticRole, "host-a.example")
	baseline := syntheticBaseline()
	baseline["memoryMB"] = "1048576"
	values := configuration.Values{Baseline: baseline}

	requireReason(t, configuration.ValidateEntry(role, templates, configuration.LayerBaseline, "", baseline), configuration.ReasonValueOutOfRange)

	_, refusal := configuration.Compute(role, templates, instances, configuration.Values{}, values)
	requireReason(t, refusal, configuration.ReasonValueOutOfRange)
	if refusal.Key != "memoryMB" {
		t.Fatalf("refusal key = %q, want memoryMB", refusal.Key)
	}
}

func TestATypedValueOutsideItsTypeIsRefusedAtEntry(t *testing.T) {
	_, role, templates := zookeeper(t)
	baseline := zookeeperBaseline()
	baseline["tickTime"] = "soon"

	requireReason(t, configuration.ValidateEntry(role, templates, configuration.LayerBaseline, "", baseline), configuration.ReasonValueNotAnInteger)
}

func TestAValueOutsideTheSurfaceOrItsTemplateIsRefusedAtEntry(t *testing.T) {
	_, role, templates := zookeeper(t)
	outside := zookeeperBaseline()
	outside["quorumPort"] = "2888"
	requireReason(t, configuration.ValidateEntry(role, templates, configuration.LayerBaseline, "", outside), configuration.ReasonKeyOutsideSurface)

	unrendered := configuration.Templates{"templates/zookeeper/zoo.cfg": "clientPort=2181\n"}
	requireReason(t, configuration.ValidateEntry(role, unrendered, configuration.LayerBaseline, "", zookeeperBaseline()), configuration.ReasonKeyNotRendered)
}

func TestARequiredKeyWithoutAnyLayerIsRefusedAtPlanTime(t *testing.T) {
	_, role, templates := zookeeper(t)
	baseline := zookeeperBaseline()
	delete(baseline, "syncLimit")

	_, refusal := configuration.Compute(role, templates, placed("zk", "host-a.example"), configuration.Values{}, configuration.Values{Baseline: baseline})
	requireReason(t, refusal, configuration.ReasonKeyRequired)
}

func TestTwoVotersOnOneHostMayNotShareTheClientPort(t *testing.T) {
	_, role, templates := zookeeper(t)
	shared := []configuration.Instance{
		{Instance: "zk1", Host: "host-a.example"},
		{Instance: "zk2", Host: "host-a.example"},
		{Instance: "zk3", Host: "host-b.example"},
	}

	_, refusal := configuration.Compute(role, templates, shared, configuration.Values{}, configuration.Values{Baseline: zookeeperBaseline()})
	requireReason(t, refusal, configuration.ReasonValueRepeatedOnSharedHost)
	if refusal.Key != "clientPort" || refusal.Params[configuration.ParamOther] == "" {
		t.Fatalf("refusal = %s, want the colliding clientPort and the other instance", refusal.Error())
	}
}

func TestOneBaselineAndOneOverrideConfigureTheThreeVoters(t *testing.T) {
	_, role, templates := zookeeper(t)
	instances := []configuration.Instance{
		{Instance: "zk1", Host: "host-a.example"},
		{Instance: "zk2", Host: "host-b.example"},
		{Instance: "zk3", Host: "host-c.example"},
	}
	values := configuration.Values{
		Baseline:  zookeeperBaseline(),
		Overrides: map[string]map[string]string{"zk2": {"clientPort": "2182"}},
	}

	computed, refusal := configuration.Compute(role, templates, instances, configuration.Values{}, values)
	if refusal != nil {
		t.Fatalf("one baseline and one override were refused: %s", refusal.Error())
	}
	if len(computed.Files) != 3 {
		t.Fatalf("rendered files = %d, want one per voter", len(computed.Files))
	}
	if computed.Files[0].Digest == computed.Files[1].Digest {
		t.Fatalf("zk1 and zk2 render the same digest, want the override rendered")
	}
	if computed.Instances[1].Layers["clientPort"] != configuration.LayerOverride {
		t.Fatalf("zk2 clientPort layer = %q, want override", computed.Instances[1].Layers["clientPort"])
	}
	if computed.Instances[0].Layers["clientPort"] != configuration.LayerBaseline {
		t.Fatalf("zk1 clientPort layer = %q, want baseline", computed.Instances[0].Layers["clientPort"])
	}
}

func TestAOneBaselineAndOneOverrideChangeConfiguresTwentyInstances(t *testing.T) {
	role, templates := synthetic()
	hosts := make([]string, 0, 20)
	for index := 1; index <= 20; index++ {
		hosts = append(hosts, fmt.Sprintf("worker-%02d.example", index))
	}
	instances := placed(syntheticRole, hosts...)
	values := configuration.Values{
		Baseline:  syntheticBaseline(),
		Overrides: map[string]map[string]string{syntheticRole + "20": {"label": "spare"}},
	}

	computed, refusal := configuration.Compute(role, templates, instances, configuration.Values{}, values)
	if refusal != nil {
		t.Fatalf("one baseline and one override were refused: %s", refusal.Error())
	}
	if len(computed.Files) != 20 {
		t.Fatalf("rendered files = %d, want 20", len(computed.Files))
	}
	last := computed.Files[19]
	if last.Instance != syntheticRole+"20" || last.Host != "worker-20.example" {
		t.Fatalf("last rendered file = %s/%s", last.Instance, last.Host)
	}
	if computed.Files[0].Digest == last.Digest {
		t.Fatalf("the override did not change the rendered digest")
	}
	overridden := make([]configuration.DiffEntry, 0, 1)
	for _, entry := range computed.Diff {
		if entry.Layer == configuration.LayerOverride {
			overridden = append(overridden, entry)
		}
	}
	if len(overridden) != 1 || overridden[0].Key != "label" || overridden[0].After != "spare" {
		t.Fatalf("override entries = %+v, want the single label entry", overridden)
	}
}

func TestTheDiffNamesTheWinningLayerAndWhatItReplaced(t *testing.T) {
	_, role, templates := zookeeper(t)
	instances := placed("zk", "host-a.example", "host-b.example", "host-c.example")
	previous := configuration.Values{Baseline: zookeeperBaseline()}
	next := zookeeperBaseline()
	next["tickTime"] = "4000"
	next["initLimit"] = "20"

	computed, refusal := configuration.Compute(role, templates, instances, previous, configuration.Values{Baseline: next})
	if refusal != nil {
		t.Fatalf("the change was refused: %s", refusal.Error())
	}
	if len(computed.Diff) != 6 {
		t.Fatalf("diff = %+v, want two keys on three voters", computed.Diff)
	}
	first := computed.Diff[0]
	if first.Key != "initLimit" || first.Before != "10" || first.After != "20" || first.Layer != configuration.LayerBaseline {
		t.Fatalf("first diff entry = %+v", first)
	}
}

func TestAnOverrideForAnUnplacedInstanceIsRefused(t *testing.T) {
	_, role, templates := zookeeper(t)
	values := configuration.Values{
		Baseline:  zookeeperBaseline(),
		Overrides: map[string]map[string]string{"zk7": {"clientPort": "2182"}},
	}

	_, refusal := configuration.Compute(role, templates, placed("zk", "host-a.example"), configuration.Values{}, values)
	requireReason(t, refusal, configuration.ReasonOverrideInstanceNotPlaced)
}

func TestAnUnchangedSetOfValuesIsNotAChange(t *testing.T) {
	_, role, templates := zookeeper(t)
	instances := placed("zk", "host-a.example", "host-b.example", "host-c.example")
	values := configuration.Values{Baseline: zookeeperBaseline()}

	_, refusal := configuration.Compute(role, templates, instances, values, values)
	requireReason(t, refusal, configuration.ReasonNoChange)
}

func TestADeclaredPrerequisiteOnThePlacementIsValidated(t *testing.T) {
	_, role, templates := zookeeper(t)
	values := configuration.Values{
		Baseline: zookeeperBaseline(),
		Overrides: map[string]map[string]string{
			"zk2": {"clientPort": "2182"},
			"zk3": {"clientPort": "2183"},
		},
	}
	instances := []configuration.Instance{
		{Instance: "zk1", Host: "host-a.example"},
		{Instance: "zk2", Host: "host-b.example"},
		{Instance: "zk3", Host: "host-b.example"},
	}

	_, refusal := configuration.Compute(role, templates, instances, configuration.Values{}, values)
	requireReason(t, refusal, configuration.ReasonPrerequisiteUnsatisfied)
	if refusal.Params[configuration.ParamPrerequisite] != configuration.PrerequisiteDistinctHosts {
		t.Fatalf("refusal = %s, want the distinct-hosts prerequisite", refusal.Error())
	}
}

func TestAnOddVoterCountPrerequisiteIsValidated(t *testing.T) {
	role, templates := synthetic()
	role.HA = []definition.Prerequisite{{Prerequisite: configuration.PrerequisiteOddVoterCount, Description: "odd"}}
	values := configuration.Values{
		Baseline:  syntheticBaseline(),
		Overrides: map[string]map[string]string{syntheticRole + "2": {"port": "2182"}},
	}

	_, refusal := configuration.Compute(role, templates, placed(syntheticRole, "host-a.example", "host-b.example"), configuration.Values{}, values)
	requireReason(t, refusal, configuration.ReasonPrerequisiteUnsatisfied)
}

func TestASecretReferenceIsValidatedAndRenderedAsAReference(t *testing.T) {
	role, templates := synthetic()
	baseline := syntheticBaseline()
	baseline["truststore"] = "plaintext-secret"

	requireReason(t, configuration.ValidateEntry(role, templates, configuration.LayerBaseline, "", baseline), configuration.ReasonValueNotASecretReference)

	baseline["truststore"] = "{synthetic.truststore}"
	computed, refusal := configuration.Compute(role, templates, placed(syntheticRole, "host-a.example"), configuration.Values{}, configuration.Values{Baseline: baseline})
	if refusal != nil {
		t.Fatalf("a secret reference was refused: %s", refusal.Error())
	}
	if computed.Files[0].Content != syntheticTemplate {
		t.Fatalf("rendered file = %q", computed.Files[0].Content)
	}
}
