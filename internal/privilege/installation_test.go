package privilege_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func TestTheAgentsListCarriesTheDeclaredInstallationOfOneFamily(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, rolemanifest.Agent)

	requireLines(t, list.Sudoers,
		"odh-agent ALL=(root) NOPASSWD: /usr/sbin/groupadd --system odh-hdfs",
		"odh-agent ALL=(root) NOPASSWD: /usr/sbin/useradd --system --no-create-home --gid odh-hdfs --home-dir /var/lib/odh-hdfs --shell /sbin/nologin odh-hdfs",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/namenode/conf",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/log/odh-hdfs",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/lib/odh-hdfs",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/install -d -m 0700 -o odh-agent -g odh-agent /var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/tee /var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf/zoo.cfg",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/install -m 0644 -o root -g root /var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf/zoo.cfg /etc/zookeeper/zookeeper-voter/conf/zoo.cfg",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/etc/* /etc/hadoop/namenode/conf/",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/systemd/* /etc/systemd/system/",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl daemon-reload",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl enable odh-namenode-nn1.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl enable odh-datanode-*.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *",
	)
}

func TestTheAgentsListCreatesTheAccountOfEveryFamilyOnce(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)
	list := listFor(t, emitted, rolemanifest.Agent)

	for _, family := range manifest.Families {
		requireLines(t, list.Sudoers,
			"odh-agent ALL=(root) NOPASSWD: /usr/sbin/groupadd --system "+family.Group,
			"odh-agent ALL=(root) NOPASSWD: /usr/sbin/useradd --system --no-create-home --gid "+family.Group+
				" --home-dir "+manifest.Roots.Home+"/"+family.Account+" --shell "+entry.NologinShell+" "+family.Account,
		)
		for _, role := range family.Roles {
			requireLines(t, list.Sudoers, "odh-agent ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root "+manifest.ConfigurationPath(family.Artifact, role.Role))
		}
	}

	count := strings.Count(list.Sudoers, entry.UseraddPath+" --system")
	if count != len(manifest.Families) {
		t.Fatalf("the agent's list creates %d accounts, want one per family (%d)", count, len(manifest.Families))
	}
}

func TestTheAgentsListEnablesEveryDeclaredRoleInstanceAndNoPatternItDoesNotDeclare(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)
	list := listFor(t, emitted, rolemanifest.Agent)

	for _, instance := range manifest.RoleInstances() {
		if instance.Management {
			continue
		}
		requireLines(t, list.Sudoers, "odh-agent ALL=(root) NOPASSWD: "+entry.Systemctl("enable", instance.Unit).Text())
	}
	for _, pattern := range manifest.RoleInstancePatterns() {
		requireLines(t, list.Sudoers, "odh-agent ALL=(root) NOPASSWD: "+entry.Systemctl("enable", pattern.Unit).Text())
	}

	enables := 0
	for _, item := range list.Entries {
		if item.Command.Command != entry.SystemctlPath || item.Command.Arguments[0] != "enable" {
			continue
		}
		enables++
	}
	declared := len(manifest.RoleInstances()) - len(manifest.ManagementRoles) + len(manifest.RoleInstancePatterns())
	if enables != declared {
		t.Fatalf("the agent's list enables %d units, want one per declared role instance and pattern (%d)", enables, declared)
	}
}

func TestTheRoleUnitEnablementBelongsToTheAgentsListAlone(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)
	agent := listFor(t, emitted, rolemanifest.Agent)
	manager := listFor(t, emitted, rolemanifest.Manager)

	enables := make([]string, 0, len(manifest.RoleInstances())+len(manifest.RoleInstancePatterns()))
	for _, instance := range manifest.RoleInstances() {
		if !instance.Management {
			enables = append(enables, entry.Systemctl("enable", instance.Unit).Text())
		}
	}
	for _, pattern := range manifest.RoleInstancePatterns() {
		enables = append(enables, entry.Systemctl("enable", pattern.Unit).Text())
	}
	if len(enables) == 0 {
		t.Fatal("the starter set declares no role instance to enable")
	}

	for _, text := range enables {
		if !agent.Admits(text) {
			t.Fatalf("the agent's list is missing the enablement %q", text)
		}
		if manager.Admits(text) {
			t.Fatalf("the manager's list still carries the enablement %q, which no manager-side runtime executes", text)
		}
	}
}

func TestTheManagersListKeepsTheEntriesHostPreparationAndTheManagerStillExecute(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)
	list := listFor(t, emitted, rolemanifest.Manager)
	agent := manifest.Accounts[rolemanifest.Agent]

	requireLines(t, list.Sudoers,
		"odh-manager ALL=(root) NOPASSWD: /usr/sbin/groupadd --system "+agent.Group,
		"odh-manager ALL=(root) NOPASSWD: /usr/sbin/useradd --system --no-create-home --gid "+agent.Group+
			" --home-dir "+agent.Home+" --shell "+entry.NologinShell+" "+agent.Name,
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m "+manifest.Bootstrap.Staging.Mode+" -o odh-manager -g odh-manager "+manifest.Bootstrap.Staging.Path,
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl start "+manifest.Bootstrap.Agent.EnrollmentUnit,
		"odh-manager ALL=(root) NOPASSWD: /usr/sbin/groupadd --system odh-hdfs",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/namenode/conf",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/lib/odh-hdfs",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/odh-manager/conf",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-manager.service",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-agent.service",
	)
}

func TestTheManagersListHandsOverThePayloadAndTheDaemonReloadToTheAgent(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)
	manager := listFor(t, emitted, rolemanifest.Manager)
	agent := listFor(t, emitted, rolemanifest.Agent)

	payload := func(item privilege.Entry) bool {
		if item.Command.Command != entry.InstallPath {
			return false
		}
		for _, argument := range item.Command.Arguments {
			if strings.HasSuffix(argument, "/etc/*") || strings.HasSuffix(argument, "/systemd/*") {
				return true
			}
		}
		return false
	}
	reload := func(item privilege.Entry) bool {
		return item.Command.Command == entry.SystemctlPath && len(item.Command.Arguments) == 1 && item.Command.Arguments[0] == "daemon-reload"
	}
	carried := func(list privilege.List, admitted func(privilege.Entry) bool) int {
		count := 0
		for _, item := range list.Entries {
			if admitted(item) {
				count++
			}
		}
		return count
	}

	for name, admitted := range map[string]func(privilege.Entry) bool{"payload": payload, "daemon reload": reload} {
		if kept := carried(manager, admitted); kept != 0 {
			t.Fatalf("the manager's list still carries %d %s entries", kept, name)
		}
		if missing := carried(agent, admitted); missing == 0 {
			t.Fatalf("the agent's list carries no %s entry", name)
		}
	}
}

func TestBothListsParseAsSudoersWithTheEntryEachLineDeclares(t *testing.T) {
	emitted := emit(t, starterSet(t))

	for _, list := range emitted.Lists {
		lines := strings.Split(strings.TrimSuffix(list.Sudoers, "\n"), "\n")
		if len(lines) != len(list.Entries)+1 {
			t.Fatalf("the %s list carries %d lines for %d entries", list.Account, len(lines), len(list.Entries))
		}
		if lines[0] != "Defaults:"+list.Account+" !requiretty" {
			t.Fatalf("the %s list does not open with its defaults line: %q", list.Account, lines[0])
		}

		granted := make([]string, 0, len(lines)-1)
		for _, line := range lines[1:] {
			granted = append(granted, "    "+strings.SplitN(line, "ALL=", 2)[1])
		}
		parsed, err := sudoers.ParseListing("User " + list.Account + " may run the following commands on node-a:\n" +
			strings.Join(granted, "\n") + "\n")
		if err != nil {
			t.Fatalf("the %s list does not parse as sudoers: %v", list.Account, err)
		}
		if len(parsed.Grants) != len(list.Entries) {
			t.Fatalf("the %s list parses %d grants for %d entries", list.Account, len(parsed.Grants), len(list.Entries))
		}
		for _, item := range list.Entries {
			if !parsed.Admits(item.Text()) {
				t.Fatalf("the %s list does not admit the entry it renders: %q", list.Account, item.Text())
			}
			if !list.Admits(item.Text()) {
				t.Fatalf("the %s list does not admit its own entry: %q", list.Account, item.Text())
			}
		}
	}
}

func TestAConfigurationFileOutsideTheRoleConfigurationDirectoryIsRefused(t *testing.T) {
	manifest := starterSet(t)
	manifest.Families = copyFamilies(manifest.Families)
	manifest.Families[0].Roles[0].ConfigurationFiles = []rolemanifest.ConfigurationFile{{
		Path:     "/tmp/" + "zoo.cfg",
		Mode:     "0644",
		Owner:    "root",
		Group:    "root",
		Template: "templates/zookeeper/zoo.cfg",
	}}

	_, err := privilege.Emit(manifest, testResolver)
	if err == nil {
		t.Fatal("the generator emitted an install to a destination the role manifest does not declare")
	}
	refusal, ok := err.(*privilege.Refusal)
	if !ok || refusal.Rule != privilege.RuleForbiddenDestination {
		t.Fatalf("the refusal = %v, want %s", err, privilege.RuleForbiddenDestination)
	}
}

func TestAConfigurationFileNamingAnUndeclaredAccountIsRefused(t *testing.T) {
	manifest := starterSet(t)
	manifest.Families = copyFamilies(manifest.Families)
	for family := range manifest.Families {
		for role := range manifest.Families[family].Roles {
			files := manifest.Families[family].Roles[role].ConfigurationFiles
			if len(files) == 0 {
				continue
			}
			copied := make([]rolemanifest.ConfigurationFile, len(files))
			copy(copied, files)
			copied[0].Owner = "svc-undeclared"
			manifest.Families[family].Roles[role].ConfigurationFiles = copied
			_, err := privilege.Emit(manifest, testResolver)
			if err == nil {
				t.Fatal("the generator emitted an install owned by an account the role manifest does not declare")
			}
			refusal, ok := err.(*privilege.Refusal)
			if !ok || refusal.Rule != privilege.RuleForbiddenAccount {
				t.Fatalf("the refusal = %v, want %s", err, privilege.RuleForbiddenAccount)
			}
			return
		}
	}
	t.Fatal("the starter set declares no configuration file, so the refusal was never exercised")
}

func TestAManagementRoleNamingAComponentRoleIsRefusedForItsUnit(t *testing.T) {
	manifest := starterSet(t)
	manifest.ManagementRoles = copyManagementRoles(manifest.ManagementRoles)
	manifest.ManagementRoles[0].Role = manifest.Families[1].Roles[0].Role

	_, err := privilege.Emit(manifest, testResolver)
	if err == nil {
		t.Fatal("the generator emitted a management singleton unit that names a component role")
	}
	refusal, ok := err.(*privilege.Refusal)
	if !ok || refusal.Rule != privilege.RuleForbiddenUnit {
		t.Fatalf("the refusal = %v, want %s", err, privilege.RuleForbiddenUnit)
	}
}

func copyFamilies(families []rolemanifest.Family) []rolemanifest.Family {
	copied := make([]rolemanifest.Family, len(families))
	for index, family := range families {
		copied[index] = family
		copied[index].Roles = make([]rolemanifest.Role, len(family.Roles))
		copy(copied[index].Roles, family.Roles)
	}
	return copied
}

func copyManagementRoles(roles []rolemanifest.ManagementRole) []rolemanifest.ManagementRole {
	copied := make([]rolemanifest.ManagementRole, len(roles))
	copy(copied, roles)
	return copied
}

func TestTheAdmissionRunsTheDeclaredDirectoryCreationAndNothingElse(t *testing.T) {
	manifest := starterSet(t)
	admission := privilege.Admit(manifest)

	for _, family := range manifest.Families {
		for _, role := range family.Roles {
			directory := privilege.DirectoryEntry(privilege.DirectoryPlacementOf(rolemanifest.DirectoryConfiguration, family.Account, family.Group), manifest.ConfigurationPath(family.Artifact, role.Role))
			if command, admitted := admission.Command(directory.Argv()); !admitted {
				t.Fatalf("the configuration directory %q was refused", directory.Text())
			} else if command.Account != agentAccount {
				t.Fatalf("command account = %q, want the list %q", command.Account, agentAccount)
			}
		}
		logDirectory := privilege.DirectoryEntry(privilege.DirectoryPlacementOf(rolemanifest.DirectoryLog, family.Account, family.Group), manifest.LogPath(family.Account))
		if _, admitted := admission.Command(logDirectory.Argv()); !admitted {
			t.Fatalf("the log directory %q was refused", logDirectory.Text())
		}
	}

	undeclared := privilege.DirectoryEntry(privilege.DirectoryPlacementOf(rolemanifest.DirectoryConfiguration, "root", "root"), "/etc/undeclared")
	if command, admitted := admission.Command(undeclared.Argv()); admitted {
		t.Fatalf("an undeclared directory was admitted through %q", command.Entry.Text())
	}
}

func TestTheConfigurationPlacementEntriesBelongToTheAgentsListAlone(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)
	agent := listFor(t, emitted, rolemanifest.Agent)
	manager := listFor(t, emitted, rolemanifest.Manager)

	placements := privilege.DeclaredPlacements(manifest)
	if len(placements) == 0 {
		t.Fatal("the declared role manifest carries no configuration placement")
	}
	for _, placement := range placements {
		if placement.Account != manifest.Accounts[rolemanifest.Agent].Name {
			t.Fatalf("the placement of %s is owned by %q, want the agent's own account", placement.Destination, placement.Account)
		}
		if !strings.HasPrefix(placement.Directory, manifest.Accounts[rolemanifest.Agent].Home+"/") {
			t.Fatalf("the staging directory %s is not inside the agent's home", placement.Directory)
		}
		for _, command := range placement.Commands() {
			if !agent.Admits(command.Text()) {
				t.Fatalf("the agent's list is missing the placement entry %q", command.Text())
			}
			if manager.Admits(command.Text()) {
				t.Fatalf("the manager's list still carries the placement entry %q", command.Text())
			}
		}
	}
}
