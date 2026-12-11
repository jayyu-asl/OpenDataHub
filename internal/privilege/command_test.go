package privilege_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	zookeeperRoleAccount = "odh-zookeeper"
	agentAccount         = "odh-agent"
)

func TestACommandIsAdmittedOnlyThroughTheLiteralLineTheListCarries(t *testing.T) {
	admission := privilege.Admit(starterSet(t))

	for _, verb := range []string{"start", "stop", "restart"} {
		argv := entry.Systemctl(verb, "odh-zookeeper-voter-zk1.service").Argv()
		command, admitted := admission.Command(argv)
		if !admitted {
			t.Fatalf("the admitted control %q was refused", strings.Join(argv, " "))
		}
		if command.Entry.Text() != strings.Join(argv, " ") {
			t.Fatalf("command text = %q, want the literal line %q", command.Entry.Text(), strings.Join(argv, " "))
		}
		if command.Account != agentAccount {
			t.Fatalf("command account = %q, want the list %q", command.Account, agentAccount)
		}
		if command.Entry.RunAs != "" {
			t.Fatalf("the control entry declares the run-as %q, want root", command.Entry.RunAs)
		}
	}

	for _, refused := range [][]string{
		{"/opt/odh/bundles/zookeeper-3.10.0/bin/zkServer.sh", "--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"},
		{"/opt/odh/bundles/zookeeper-3.10.0/zookeeper/bin/zkServer.sh", "--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"},
		{"/opt/odh/bundles/zookeeper-3.10.0/bin/zkServer.sh", "--config", "/etc/zookeeper/zookeeper-voter/conf", "start-foreground"},
		{"/opt/odh/bundles/zookeeper-3.10.0/bin/zkCli.sh", "-server", "127.0.0.1:2181", "setquota", "-n", "1000", "/zookeeper"},
		{"/usr/bin/systemctl", "start", "odh-agent-enrollment.service"},
		{},
	} {
		if command, admitted := admission.Command(refused); admitted {
			t.Fatalf("%q was admitted through %q, want a refusal", strings.Join(refused, " "), command.Entry.Text())
		}
	}
}

func TestAnActuatorUnitControlIsAdmittedOnlyThroughItsLiteralEntry(t *testing.T) {
	admission := privilege.Admit(starterSet(t))
	unit := "odh-zookeeper-actuator-zookeeper-setquota@zk2.service"

	command, admitted := admission.Command(entry.Systemctl("start", unit).Argv())
	if !admitted {
		t.Fatalf("the actuator control %q was refused", unit)
	}
	if command.Entry.Text() != entry.Systemctl("start", unit).Text() {
		t.Fatalf("command text = %q, want the literal line", command.Entry.Text())
	}
	if command.Entry.RunAs != "" {
		t.Fatalf("the actuator control runs as %q, want the list's root entry", command.Entry.RunAs)
	}
	if command.Account != agentAccount {
		t.Fatalf("command account = %q, want the list %q", command.Account, agentAccount)
	}

	for _, refused := range [][]string{
		entry.Systemctl("start", "odh-zookeeper-actuator-zookeeper-setquota@zk9.service").Argv(),
		entry.Systemctl("restart", unit).Argv(),
		entry.Systemctl("start", "odh-hdfs-actuator-namenode-transition-to-active@zk2.service").Argv(),
	} {
		if command, admitted := admission.Command(refused); admitted {
			t.Fatalf("%q was admitted through %q, want a refusal", strings.Join(refused, " "), command.Entry.Text())
		}
	}
}

func TestAVariableCountUnitIsAdmittedOnlyThroughTheDeclaredWildcard(t *testing.T) {
	admission := privilege.Admit(starterSet(t))

	argv := entry.Systemctl("stop", "odh-datanode-dn42.service").Argv()
	if command, admitted := admission.Command(argv); !admitted || command.Account != agentAccount {
		t.Fatalf("%q was refused: %+v", strings.Join(argv, " "), command)
	}

	for _, refused := range [][]string{
		entry.Systemctl("stop", "odh-worker-dn42.service").Argv(),
		entry.Systemctl("stop", "odh-datanode2-dn42.service").Argv(),
		{"/usr/bin/systemctl", "stop", "odh-datanode-*.service"},
		{"/usr/bin/systemctl", "stop", "odh-datanode-?n42.service"},
		{"/usr/bin/systemctl", "stop", ""},
	} {
		if command, admitted := admission.Command(refused); admitted {
			t.Fatalf("%q was admitted through %q, want a refusal", strings.Join(refused, " "), command.Entry.Text())
		}
	}
}

func TestTheCommandAdmissionNamesTheAgentsOwnList(t *testing.T) {
	manifest := starterSet(t)
	admission := privilege.Admit(manifest)

	if got, want := admission.Account, manifest.Accounts[rolemanifest.Agent].Name; got != want {
		t.Fatalf("admission account = %q, want the agent's list %q", got, want)
	}
}

func TestACommandEntryRunsAsTheAccountItDeclares(t *testing.T) {
	stop := entry.Entry{
		Command:   "/opt/odh/bundles/zookeeper-3.10.0/zookeeper/bin/zkServer.sh",
		Arguments: []string{"--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"},
		RunAs:     zookeeperRoleAccount,
	}
	admission := privilege.Admit(starterSet(t)).WithCommands([]privilege.Command{{Entry: stop, Account: agentAccount}})

	command, admitted := admission.Command(stop.Argv())
	if !admitted {
		t.Fatalf("the declared entry %q was refused", stop.Text())
	}
	if command.Entry.RunAs != zookeeperRoleAccount {
		t.Fatalf("admitted run-as = %q, want the account the entry declares", command.Entry.RunAs)
	}
	if command.Account != agentAccount {
		t.Fatalf("admitted account = %q, want the list the entry came from", command.Account)
	}
	if got, want := command.Entry.SudoArgv()[0:4], []string{entry.SudoPath, entry.NonInteractive, "-u", zookeeperRoleAccount}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("sudo argv = %v, want the run-as account before the command", command.Entry.SudoArgv())
	}

	control, admitted := privilege.Admit(starterSet(t)).Command(stop.Argv())
	if admitted {
		t.Fatalf("the command was admitted without its entry: %+v", control)
	}
}

func TestALineRendersTheRunAsTheEntryDeclares(t *testing.T) {
	list := privilege.List{Account: agentAccount, Entries: []privilege.Entry{
		{Command: entry.Systemctl("stop", "odh-zookeeper-voter-zk1.service")},
		{Command: entry.Entry{
			Command:   "/opt/odh/bundles/zookeeper-3.10.0/zookeeper/bin/zkServer.sh",
			Arguments: []string{"stop"},
			RunAs:     zookeeperRoleAccount,
		}},
	}}

	lines := []string{
		agentAccount + " ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-zookeeper-voter-zk1.service",
		agentAccount + " ALL=(" + zookeeperRoleAccount + ") NOPASSWD: /opt/odh/bundles/zookeeper-3.10.0/zookeeper/bin/zkServer.sh stop",
	}
	for index, item := range list.Entries {
		if got := list.Line(item); got != lines[index] {
			t.Fatalf("line = %q, want %q", got, lines[index])
		}
	}
}

func TestTheAgentAdmitsTheConfigurationPlacementAndNothingWider(t *testing.T) {
	manifest := starterSet(t)
	admission := privilege.Admit(manifest)

	placements := privilege.DeclaredPlacements(manifest)
	if len(placements) == 0 {
		t.Fatal("the declared role manifest carries no configuration placement")
	}
	for _, placement := range placements {
		for _, command := range placement.Commands() {
			admitted, granted := admission.Command(command.Argv())
			if !granted {
				t.Fatalf("the placement entry %q was refused", command.Text())
			}
			if admitted.Entry.Text() != command.Text() || admitted.Account != agentAccount {
				t.Fatalf("admitted %+v, want the placement entry on the agent's list", admitted)
			}
		}
		if _, granted := admission.Command([]string{entry.TeePath, placement.Staged + ".other"}); granted {
			t.Fatalf("a staging write outside the declared staging path was admitted")
		}
		if _, granted := admission.Command([]string{entry.InstallPath, "-m", placement.Mode, "-o", placement.Owner, "-g", placement.Group, placement.Staged, "/etc/elsewhere/conf/zoo.cfg"}); granted {
			t.Fatalf("an install to a destination the manifest does not declare was admitted")
		}
		if _, granted := admission.Command([]string{entry.InstallPath, "-m", placement.Mode, "-o", placement.Owner, "-g", placement.Group, "/var/lib/odh-manager/bootstrap/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf/zoo.cfg", placement.Destination}); granted {
			t.Fatalf("an install from the manager's staging path was admitted")
		}
	}
}

func TestTheInstallationEntriesAdmitTheCommandTheyPinAndNothingElse(t *testing.T) {
	manifest := starterSet(t)
	admission := privilege.Admit(manifest)

	install := []string{entry.DnfPath, "-y", "--disablerepo=*", "--enablerepo=" + manifest.OfflineRepository, "install", "hadoop", "zookeeper"}
	command, admitted := admission.Command(install)
	if !admitted {
		t.Fatalf("the W3 install %q was refused", strings.Join(install, " "))
	}
	if command.Account != agentAccount || command.Entry.RunAs != "" {
		t.Fatalf("admitted command = %+v, want the agent's list as root", command)
	}
	if sudo := command.Entry.SudoArgv(); sudo[0] != entry.SudoPath || sudo[2] != entry.DnfPath {
		t.Fatalf("sudo argv = %v, want the pinned install behind sudo -n", sudo)
	}

	payload := []string{entry.InstallPath, "-m", "0644", "/opt/odh/bundles/hadoop-3.5.0/etc/core-site.xml", "/etc/hadoop/namenode/conf/"}
	if _, admitted := admission.Command(payload); !admitted {
		t.Fatalf("the W2 payload install %q was refused", strings.Join(payload, " "))
	}
	if _, admitted := admission.Command(entry.Systemctl("daemon-reload", "").Argv()); !admitted {
		t.Fatal("the daemon reload was refused")
	}
	if _, admitted := admission.Command(entry.Systemctl("enable", "odh-zookeeper-voter-zk1.service").Argv()); !admitted {
		t.Fatal("the unit enablement was refused")
	}
}

func TestACommandNoEntryAdmitsIsRefusedWhateverItLooksLike(t *testing.T) {
	manifest := starterSet(t)
	admission := privilege.Admit(manifest)

	refused := map[string][]string{
		"a shell":                              {"/bin/sh", "-c", "dnf -y install hadoop"},
		"a chained command":                    {entry.DnfPath, "-y", "install", "hadoop", "&&", "/usr/bin/id"},
		"a separated command":                  {entry.DnfPath, "-y", "install", "hadoop", ";"},
		"an environment":                       {"/usr/bin/env", "LC_ALL=C", entry.DnfPath, "-y", "install", "hadoop"},
		"an action on a find":                  {"/usr/bin/find", "/opt/odh/bundles", "-exec", "/bin/sh", "-c", "id", ";"},
		"an option the entry does not pin":     {entry.DnfPath, "-y", "--enablerepo=" + manifest.OfflineRepository, "install", "hadoop"},
		"a shell wildcard in the packages":     {entry.DnfPath, "-y", "--disablerepo=*", "--enablerepo=" + manifest.OfflineRepository, "install", "*"},
		"a unit the manifest does not declare": entry.Systemctl("restart", "odh-hdfs-namenode-nn9.service").Argv(),
	}
	for name, argv := range refused {
		if command, admitted := admission.Command(argv); admitted {
			t.Fatalf("%s was admitted through %q", name, command.Entry.Text())
		}
	}
}

func TestACommandVectorThatIsNotStructuralIsRefused(t *testing.T) {
	admission := privilege.Admit(starterSet(t))

	sixtyFive := make([]string, 65)
	for index := range sixtyFive {
		sixtyFive[index] = entry.SystemctlPath
	}
	refused := map[string][]string{
		"no argument vector": nil,
		"an empty argument":  {entry.SystemctlPath, ""},
		"sixty-five entries": sixtyFive,
		"an oversized token": {entry.SystemctlPath, strings.Repeat("a", 1025)},
	}
	for name, argv := range refused {
		if _, admitted := admission.Command(argv); admitted {
			t.Fatalf("%s was admitted", name)
		}
	}
}
