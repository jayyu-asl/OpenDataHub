package coverage_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/coverage"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	definitionsDirectory = "../../contracts/definitions"
	definitionSchemaPath = "../../contracts/definitions/definition.schema.json"
	platformPath         = "../../contracts/roles/platform.json"
)

func generatedDeployment(t *testing.T, mutate func(definitions []definition.Definition)) (rolemanifest.Manifest, privilege.Emitted) {
	t.Helper()

	definitions := shippedDefinitions(t)
	if mutate != nil {
		mutate(definitions)
	}

	source, err := os.ReadFile(platformPath)
	if err != nil {
		t.Fatalf("read the platform document: %v", err)
	}
	platform, err := rolemanifest.ParsePlatform(source)
	if err != nil {
		t.Fatalf("parse the platform document: %v", err)
	}
	manifest, err := rolemanifest.Generate(definitions, platform)
	if err != nil {
		t.Fatalf("generate the role manifest: %v", err)
	}
	return manifest, emitFor(t, manifest)
}

func shippedDefinitions(t *testing.T) []definition.Definition {
	t.Helper()

	registry, err := definition.LoadAll(definitionsDirectory, definitionSchemaPath)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	return registry.All()
}

func emitFor(t *testing.T, manifest rolemanifest.Manifest) privilege.Emitted {
	t.Helper()

	pinned, err := distribution.Load("../../contracts/distribution/distribution-manifest.json", "../../contracts/distribution/distribution-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the distribution manifest: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	return emitted
}

func TestEveryEmittedActuatorIsDeclaredByADefinition(t *testing.T) {
	manifest, emitted := generatedDeployment(t, nil)

	if gaps := coverage.Actuators(manifest, emitted); len(gaps) != 0 {
		t.Fatalf("the generated manifest emits actuators its definitions do not declare: %+v", gaps)
	}

	foreign := privilege.Emitted{Lists: emitted.Lists, Units: append(append([]privilege.Unit{}, emitted.Units...),
		privilege.Unit{Unit: "odh-hdfs-actuator-namenode-restart@nn1.service", Account: "odh-hdfs"})}
	gaps := coverage.Actuators(manifest, foreign)
	if len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want the one actuator no definition declares", gaps)
	}
	if gaps[0].Reason != coverage.ReasonActuatorNotDeclared || gaps[0].Unit != "odh-hdfs-actuator-namenode-restart@nn1.service" {
		t.Fatalf("gap = %+v, want the undeclared actuator unit named", gaps[0])
	}
}

func TestADeclaredActuatorWithoutItsListEntriesIsReportedAgainstItsRole(t *testing.T) {
	manifest, emitted := generatedDeployment(t, nil)

	reduced := withoutEntry(emitted, rolemanifest.Agent, "/usr/bin/systemctl start odh-zookeeper-actuator-zookeeper-setquota@zk1.service")
	gaps := coverage.Actuators(manifest, reduced)
	if len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want the one missing actuator entry", gaps)
	}
	if gaps[0].Role != "zookeeper-voter" || gaps[0].Instance != "zk1" || gaps[0].Account != manifest.Accounts[rolemanifest.Agent].Name {
		t.Fatalf("gap = %+v, want the zookeeper-voter pairing on zk1", gaps[0])
	}
}

func TestADefinitionChangeMovesTheManifestAndThePrivilegeListTogether(t *testing.T) {
	baseline, baselineEmitted := generatedDeployment(t, nil)

	mutated, emitted := generatedDeployment(t, func(definitions []definition.Definition) {
		for index := range definitions {
			if definitions[index].ID != "zookeeper" {
				continue
			}
			observer := definitions[index].Roles[0]
			body, err := json.Marshal(observer)
			if err != nil {
				t.Fatalf("copy the zookeeper role: %v", err)
			}
			var copied definition.Role
			if err := json.Unmarshal(body, &copied); err != nil {
				t.Fatalf("copy the zookeeper role: %v", err)
			}
			copied.Role = "zookeeper-observer"
			copied.Instances = definition.Instances{Kind: definition.InstancesFixed, Values: []string{"zk4"}}
			copied.Actions = nil
			copied.Units = nil
			copied.Configuration.Files = nil
			copied.Privileges = nil
			for directory := range copied.Directories {
				copied.Directories[directory].Path = strings.Replace(copied.Directories[directory].Path, "zookeeper-voter", "zookeeper-observer", 1)
			}
			definitions[index].Roles = append(definitions[index].Roles, copied)
		}
	})

	if len(mutated.Families) != len(baseline.Families) {
		t.Fatalf("families = %d, want the baseline %d", len(mutated.Families), len(baseline.Families))
	}
	if !strings.Contains(string(generatedDocument(t, mutated)), "zookeeper-observer") {
		t.Fatal("the generated manifest does not carry the role the definition now declares")
	}
	if !containsEntry(emitted, rolemanifest.Manager, "/usr/bin/install -d -m 0755 -o root -g root /etc/zookeeper/zookeeper-observer/conf") {
		t.Fatal("the manager's list does not create the configuration directory of the new role")
	}
	if !containsEntry(emitted, rolemanifest.Agent, "/usr/bin/systemctl enable odh-zookeeper-observer-zk4.service") {
		t.Fatal("the agent's list does not enable the unit of the new role instance")
	}
	if containsEntry(emitted, rolemanifest.Manager, "/usr/bin/systemctl enable odh-zookeeper-observer-zk4.service") {
		t.Fatal("the manager's list enables a role instance unit no manager-side runtime enables")
	}
	if !containsEntry(emitted, rolemanifest.Agent, "/usr/bin/systemctl start odh-zookeeper-observer-zk4.service") {
		t.Fatal("the agent's list does not control the unit of the new role instance")
	}
	if containsEntry(baselineEmitted, rolemanifest.Agent, "/usr/bin/systemctl enable odh-zookeeper-observer-zk4.service") {
		t.Fatal("the baseline list already enables the unit of a role no definition declared")
	}
	if gaps := coverage.Actuators(mutated, emitted); len(gaps) != 0 {
		t.Fatalf("the mutated pair leaves actuator gaps: %+v", gaps)
	}
	if gaps := coverage.Deployment(mutated, emitted); len(gaps) != 0 {
		t.Fatalf("the mutated pair leaves coverage gaps: %+v", gaps)
	}
}

func generatedDocument(t *testing.T, manifest rolemanifest.Manifest) []byte {
	t.Helper()

	source, err := rolemanifest.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal the generated manifest: %v", err)
	}
	return source
}

func containsEntry(emitted privilege.Emitted, key, text string) bool {
	list, declared := emitted.List(key)
	if !declared {
		return false
	}
	for _, item := range list.Entries {
		if item.Text() == text {
			return true
		}
	}
	return false
}
