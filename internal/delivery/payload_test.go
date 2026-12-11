package delivery

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

type payloadSourcesFixture struct {
	manifest rolemanifest.Manifest
	emitted  privilege.Emitted
	list     privilege.List
	pinned   distribution.Manifest
}

func newPayloadSourcesFixture(t *testing.T) payloadSourcesFixture {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	pinned, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	list, declared := emitted.List(rolemanifest.Agent)
	if !declared {
		t.Fatal("the emitted lists carry no agent's list")
	}
	return payloadSourcesFixture{manifest: manifest, emitted: emitted, list: list, pinned: pinned}
}

func namedEntries(names ...string) []distribution.Entry {
	entries := make([]distribution.Entry, 0, len(names))
	for _, name := range names {
		entries = append(entries, distribution.Entry{Path: name, Content: []byte(name + "\n")})
	}
	return entries
}

func TestOneBundleIsInstalledByExactlyTheEntriesTheEmittedListCarries(t *testing.T) {
	f := newPayloadSourcesFixture(t)

	reference, err := f.pinned.Resolve("hadoop")
	if err != nil {
		t.Fatalf("resolve the hadoop bundle: %v", err)
	}
	bundle := payloadBundle{reference: reference, roles: []string{"namenode", "datanode"}}
	commands, refusal := payloadCommands(f.manifest, bundle, namedEntries(
		"bin/hdfs",
		"etc/core-site.xml",
		"etc/hdfs-site.xml",
		"systemd/odh-namenode-nn1.service",
		"systemd/odh-namenode-nn2.service",
	))
	if refusal != nil {
		t.Fatalf("build the commands of the bundle: %+v", refusal)
	}

	base := "/opt/odh/bundles/hadoop-3.5.0-0183bf060292"
	want := []string{
		entry.InstallPath + " -m 0644 " + base + "/etc/core-site.xml /etc/hadoop/namenode/conf/",
		entry.InstallPath + " -m 0644 " + base + "/etc/hdfs-site.xml /etc/hadoop/namenode/conf/",
		entry.InstallPath + " -m 0644 " + base + "/etc/core-site.xml /etc/hadoop/datanode/conf/",
		entry.InstallPath + " -m 0644 " + base + "/etc/hdfs-site.xml /etc/hadoop/datanode/conf/",
		entry.InstallPath + " -m 0644 " + base + "/systemd/odh-namenode-nn1.service /etc/systemd/system/",
		entry.InstallPath + " -m 0644 " + base + "/systemd/odh-namenode-nn2.service /etc/systemd/system/",
		entry.SystemctlPath + " daemon-reload",
	}
	if len(commands) != len(want) {
		t.Fatalf("commands = %v, want %v", textOf(commands), want)
	}
	for index, command := range commands {
		if command.Text() != want[index] {
			t.Fatalf("command %d = %q, want %q", index, command.Text(), want[index])
		}
		if !f.list.Admits(command.Text()) {
			t.Fatalf("the agent's list does not admit %q", command.Text())
		}
		if got := strings.Join(command.SudoArgv(), " "); got != entry.SudoPath+" "+entry.NonInteractive+" "+want[index] {
			t.Fatalf("sudo argv = %q, want the emitted entry behind sudo -n", got)
		}
	}
}

func TestThePayloadOfABundleWithoutRoleConfigurationOrUnitsInstallsNoEntry(t *testing.T) {
	f := newPayloadSourcesFixture(t)

	reference, err := f.pinned.Resolve("hadoop")
	if err != nil {
		t.Fatalf("resolve the hadoop bundle: %v", err)
	}
	commands, refusal := payloadCommands(f.manifest, payloadBundle{reference: reference, roles: []string{"namenode"}}, namedEntries("bin/hdfs"))
	if refusal != nil {
		t.Fatalf("build the commands of the bundle: %+v", refusal)
	}
	if len(commands) != 0 {
		t.Fatalf("commands = %v, want none for a payload with neither configuration nor units", textOf(commands))
	}
}

func TestAPayloadFromADirectoryTheEmittedListDoesNotCoverIsNotAdmitted(t *testing.T) {
	f := newPayloadSourcesFixture(t)

	reference, err := f.pinned.Resolve("hadoop")
	if err != nil {
		t.Fatalf("resolve the hadoop bundle: %v", err)
	}
	reference.PayloadRoot = "/opt/odh/bundles/hadoop-3.5.0"
	commands, refusal := payloadCommands(f.manifest, payloadBundle{reference: reference, roles: []string{"namenode"}}, namedEntries("etc/core-site.xml"))
	if refusal != nil {
		t.Fatalf("build the commands of the bundle: %+v", refusal)
	}
	if len(commands) != 1 {
		t.Fatalf("commands = %v, want the configuration install", textOf(commands))
	}
	if f.list.Admits(commands[0].Text()) {
		t.Fatalf("the agent's list admits %q, which lies outside the pinned payload directory", commands[0].Text())
	}
}

func TestAnIntendedRoleOfAComponentFamilySelectsItsBundleOnce(t *testing.T) {
	f := newPayloadSourcesFixture(t)

	session := &session{
		service: &Service{manifest: f.manifest, pinned: f.pinned},
		host: inventory.Host{DNSName: "node-a", IntendedRoles: []inventory.IntendedRole{
			{Role: "namenode", Instance: "nn1"},
			{Role: "datanode", Instance: "dn1"},
			{Role: "zookeeper-voter", Instance: "zk1"},
		}},
	}
	bundles, err := session.payloadBundles()
	if err != nil {
		t.Fatalf("resolve the intended bundles: %v", err)
	}
	if len(bundles) != 2 {
		t.Fatalf("bundles = %+v, want one per intended artifact", bundles)
	}
	if bundles[0].reference.ID != "hadoop" || strings.Join(bundles[0].roles, ",") != "namenode,datanode" {
		t.Fatalf("first bundle = %+v, want hadoop with both intended roles", bundles[0])
	}
	if bundles[1].reference.ID != "zookeeper" || strings.Join(bundles[1].roles, ",") != "zookeeper-voter" {
		t.Fatalf("second bundle = %+v, want zookeeper with the intended role", bundles[1])
	}
}

func TestAHostThatIntendsNoComponentBundleHasNothingToInstall(t *testing.T) {
	f := newPayloadSourcesFixture(t)

	session := &session{
		service: &Service{manifest: f.manifest, pinned: f.pinned},
		host:    inventory.Host{DNSName: "node-a", IntendedRoles: []inventory.IntendedRole{{Role: "odh-manager"}}},
	}
	bundles, err := session.payloadBundles()
	if err != nil {
		t.Fatalf("resolve the intended bundles: %v", err)
	}
	if len(bundles) != 0 {
		t.Fatalf("bundles = %+v, want none", bundles)
	}
}

func textOf(commands []entry.Entry) []string {
	texts := make([]string, 0, len(commands))
	for _, command := range commands {
		texts = append(texts, command.Text())
	}
	return texts
}
