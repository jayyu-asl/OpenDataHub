package privilege_test

import (
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	schemaPath     = "../../contracts/roles/role-manifest.schema.json"
	starterSetPath = "../../contracts/roles/starter-set.json"
)

func starterSet(t *testing.T) rolemanifest.Manifest {
	t.Helper()

	manifest, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}
	return manifest
}

func testResolver(artifact string) (privilege.Bundle, error) {
	bundles := map[string]privilege.Bundle{
		"hadoop":      {Identity: "hadoop-3.5.0", PayloadRoot: "/opt/odh/bundles"},
		"zookeeper":   {Identity: "zookeeper-3.10.0", PayloadRoot: "/opt/odh/bundles"},
		"hive":        {Identity: "hive-4.2.1", PayloadRoot: "/opt/odh/bundles"},
		"ranger":      {Identity: "ranger-2.9.0", PayloadRoot: "/opt/odh/bundles"},
		"trino":       {Identity: "trino-484", PayloadRoot: "/opt/odh/bundles"},
		"airflow":     {Identity: "airflow-3.4.0", PayloadRoot: "/opt/odh/bundles"},
		"odh-manager": {Identity: "odh-manager-0.1.0", PayloadRoot: "/opt/odh/bundles"},
		"odh-agent":   {Identity: "odh-agent-0.1.0", PayloadRoot: "/opt/odh/bundles"},
	}
	bundle, declared := bundles[artifact]
	if !declared {
		return privilege.Bundle{}, os.ErrNotExist
	}
	return bundle, nil
}

func emit(t *testing.T, manifest rolemanifest.Manifest) privilege.Emitted {
	t.Helper()

	emitted, err := privilege.Emit(manifest, testResolver)
	if err != nil {
		t.Fatalf("emit the privilege artifacts: %v", err)
	}
	return emitted
}

func listFor(t *testing.T, emitted privilege.Emitted, key string) privilege.List {
	t.Helper()

	list, declared := emitted.List(key)
	if !declared {
		t.Fatalf("no %s list was emitted", key)
	}
	return list
}

func requireLines(t *testing.T, body string, lines ...string) {
	t.Helper()

	present := make(map[string]bool)
	for _, line := range strings.Split(body, "\n") {
		present[line] = true
	}
	for _, line := range lines {
		if !present[line] {
			t.Fatalf("the list is missing the entry %q:\n%s", line, body)
		}
	}
}

func TestTheManagersListCarriesTheDeclaredAccountAndDirectoryEntriesOfOneFamily(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, rolemanifest.Manager)

	requireLines(t, list.Sudoers,
		"Defaults:odh-manager !requiretty",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/namenode/conf",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/log/odh-hdfs",
		"odh-manager ALL=(root) NOPASSWD: /usr/sbin/groupadd --system odh-hdfs",
		"odh-manager ALL=(root) NOPASSWD: /usr/sbin/useradd --system --no-create-home --gid odh-hdfs --home-dir /var/lib/odh-hdfs --shell /sbin/nologin odh-hdfs",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/lib/odh-hdfs",
	)
}

func TestTheAgentsListControlsTheDeclaredRoleUnitsWithTheAdmittedVerbs(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, rolemanifest.Agent)

	requireLines(t, list.Sudoers,
		"Defaults:odh-agent !requiretty",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-datanode-*.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-datanode-*.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-datanode-*.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-namenode-nn1.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-namenode-nn1.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-namenode-nn1.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-namenode-nn2.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-trino-worker-*.service",
	)
}

func TestManagementRolesAreAbsentFromTheAgentsList(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)
	list := listFor(t, emitted, rolemanifest.Agent)

	managementUnits := make(map[string]bool, len(manifest.ManagementRoles))
	managementDirectories := make(map[string]bool, len(manifest.ManagementRoles)*3)
	for _, management := range manifest.ManagementRoles {
		managementUnits["odh-"+management.Role+".service"] = true
		for _, path := range management.Directories {
			managementDirectories[path] = true
		}
		managementDirectories[manifest.LogPath(management.Account)] = true
		managementDirectories[manifest.LogPath(manifest.Accounts[rolemanifest.Manager].Name)] = true
	}

	for _, item := range list.Entries {
		for _, argument := range item.Command.Arguments {
			if managementUnits[argument] {
				t.Fatalf("the agent's list carries the unit of a management role: %q", item.Text())
			}
			if managementDirectories[argument] {
				t.Fatalf("the agent's list carries a management-plane directory: %q", item.Text())
			}
		}
		if strings.Contains(item.Text(), manifest.Bootstrap.Agent.EnrollmentUnit) {
			t.Fatalf("the agent's list carries the enrollment the manager performs: %q", item.Text())
		}
	}
}

func TestTheManagersListCarriesTheDeclaredPayloadUnitAndPackageEntries(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, rolemanifest.Manager)

	requireLines(t, list.Sudoers,
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/etc/* /etc/hadoop/namenode/conf/",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/etc/* /etc/hadoop/datanode/conf/",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/etc/* /etc/hadoop/nodemanager/conf/",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/systemd/* /etc/systemd/system/",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl daemon-reload",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl enable odh-datanode-*.service",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl enable odh-namenode-nn1.service",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl enable odh-agent.service",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-agent.service",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-agent.service",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-agent.service",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-manager.service",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *",
	)
}

func TestOneBundleSharedByTwoFamiliesCarriesOneConfigurationInstallPerRoleAndOneUnitInstall(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, rolemanifest.Manager)

	configuration := strings.Count(list.Sudoers, "/usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/etc/* /etc/")
	if configuration != 5 {
		t.Fatalf("the hadoop bundle carries %d configuration installs, want one per declared role of the two families", configuration)
	}
	units := strings.Count(list.Sudoers, "/usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/systemd/* /etc/systemd/system/")
	if units != 1 {
		t.Fatalf("the hadoop bundle carries %d unit installs, want one", units)
	}
}

func TestTheAgentsListStartsAndStopsEachActuatorUnitLiterally(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, rolemanifest.Agent)

	requireLines(t, list.Sudoers,
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-hdfs-actuator-namenode-transition-to-active@nn1.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-hdfs-actuator-namenode-transition-to-active@nn1.service",
		"odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-yarn-actuator-resourcemanager-refresh-queues@rm2.service",
	)

	for _, item := range list.Entries {
		if !strings.Contains(item.Text(), "actuator") {
			continue
		}
		if strings.Contains(item.Text(), "*") {
			t.Fatalf("an actuator entry is wildcarded: %q", item.Text())
		}
		if item.Command.Arguments[0] == "restart" {
			t.Fatalf("the Agent may only start or stop an actuator unit: %q", item.Text())
		}
	}
}

func TestEachActuatorUnitRunsOneLiteralCommandAsTheRoleAccount(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)

	expected := len(manifest.NativeActions)
	for _, action := range manifest.NativeActions {
		expected += len(action.Instances) - 1
	}
	if len(emitted.Units) != expected {
		t.Fatalf("emitted %d actuator units, want one per action and instance (%d)", len(emitted.Units), expected)
	}

	for _, unit := range emitted.Units {
		if strings.Contains(unit.Content, "*") {
			t.Fatalf("the actuator unit %s carries a wildcard:\n%s", unit.Unit, unit.Content)
		}
		if !strings.Contains(unit.Content, "User="+unit.Account+"\n") {
			t.Fatalf("the actuator unit %s does not run as %s:\n%s", unit.Unit, unit.Account, unit.Content)
		}
		if !strings.Contains(unit.Content, "ExecStart="+unit.ExecStart+"\n") {
			t.Fatalf("the actuator unit %s does not carry its literal ExecStart:\n%s", unit.Unit, unit.Content)
		}
	}

	for _, unit := range emitted.Units {
		if unit.Unit != "odh-hdfs-actuator-namenode-transition-to-active@nn1.service" {
			continue
		}
		if unit.ExecStart != "/opt/odh/bundles/hadoop-3.5.0/bin/hdfs haadmin -transitionToActive nn1" {
			t.Fatalf("ExecStart = %q", unit.ExecStart)
		}
		if unit.Account != "odh-hdfs" {
			t.Fatalf("User = %q", unit.Account)
		}
	}
}

func TestNoListRunsAComponentBinaryAsRootOrCarriesAKeytab(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)

	admitted := map[string]bool{
		"/usr/bin/systemctl": true,
		"/usr/bin/install":   true,
		"/usr/bin/tee":       true,
		"/usr/sbin/groupadd": true,
		"/usr/sbin/useradd":  true,
		"/usr/bin/dnf":       true,
	}
	roleAccounts := map[string]bool{}
	for _, family := range manifest.Families {
		roleAccounts[family.Account] = true
	}

	for _, list := range emitted.Lists {
		for _, item := range list.Entries {
			component := !admitted[item.Command.Command]
			if component && (item.Command.RunAs == "" || !roleAccounts[item.Command.RunAs] || list.Account != manifest.Accounts[rolemanifest.Agent].Name) {
				t.Fatalf("the %s list runs %q, a component binary outside the declared role accounts", list.Account, item.Text())
			}
			for _, forbidden := range []string{"keytab", "kinit", "patronictl"} {
				if strings.Contains(item.Text(), forbidden) {
					t.Fatalf("the %s list names %s: %q", list.Account, forbidden, item.Text())
				}
			}
		}
	}
}

func TestEveryEmittedWildcardArgumentIsADeclaredShapeAndNoOtherIsEmitted(t *testing.T) {
	emitted := emit(t, starterSet(t))

	admitted := map[string]bool{
		"/opt/odh/bundles/hadoop-3.5.0/etc/*":         true,
		"/opt/odh/bundles/hadoop-3.5.0/systemd/*":     true,
		"/opt/odh/bundles/zookeeper-3.10.0/etc/*":     true,
		"/opt/odh/bundles/zookeeper-3.10.0/systemd/*": true,
		"/opt/odh/bundles/hive-4.2.1/etc/*":           true,
		"/opt/odh/bundles/hive-4.2.1/systemd/*":       true,
		"/opt/odh/bundles/ranger-2.9.0/etc/*":         true,
		"/opt/odh/bundles/ranger-2.9.0/systemd/*":     true,
		"/opt/odh/bundles/trino-484/etc/*":            true,
		"/opt/odh/bundles/trino-484/systemd/*":        true,
		"/opt/odh/bundles/airflow-3.4.0/etc/*":        true,
		"/opt/odh/bundles/airflow-3.4.0/systemd/*":    true,
		"odh-datanode-*.service":                      true,
		"odh-nodemanager-*.service":                   true,
		"odh-trino-worker-*.service":                  true,
		"--disablerepo=*":                             true,
	}

	wildcards := 0
	for _, list := range emitted.Lists {
		for _, item := range list.Entries {
			for _, argument := range item.Command.Arguments {
				if !strings.ContainsAny(argument, "*?[]") {
					continue
				}
				wildcards++
				if argument == "*" {
					if item.Command.Command != "/usr/bin/dnf" {
						t.Fatalf("a bare wildcard is granted outside the offline repository install: %q", item.Text())
					}
					continue
				}
				if !admitted[argument] {
					t.Fatalf("the %s list carries a wildcard outside the declared shapes: %q", list.Account, item.Text())
				}
			}
		}
	}
	if wildcards == 0 {
		t.Fatal("no wildcard was emitted, so the declared shapes were never exercised")
	}
}

func TestEveryEntryIsOneCommandAndArgumentVector(t *testing.T) {
	emitted := emit(t, starterSet(t))

	for _, list := range emitted.Lists {
		prefix := list.Account + " ALL=("
		for _, item := range list.Entries {
			line := list.Line(item)
			if !strings.HasPrefix(line, prefix+item.Command.RunAsTarget()+") NOPASSWD: ") {
				t.Fatalf("the entry %q does not run as the account it declares for %s", line, list.Account)
			}
			if strings.ContainsAny(item.Text(), "(),") {
				t.Fatalf("the entry %q carries a run-as clause, a second command or an argument separator", item.Text())
			}
			if strings.Contains(item.Text(), "ALL") {
				t.Fatalf("the entry %q carries an ALL command token", item.Text())
			}
			if len(item.Argv()) != len(item.Command.Arguments)+1 {
				t.Fatalf("the entry %q is not one command and argument vector", item.Text())
			}
		}

		lines := strings.Split(strings.TrimSuffix(list.Sudoers, "\n"), "\n")
		if len(lines) != len(list.Entries)+1 {
			t.Fatalf("the %s list carries %d lines for %d entries", list.Account, len(lines), len(list.Entries))
		}
		if lines[0] != "Defaults:"+list.Account+" !requiretty" {
			t.Fatalf("the %s list does not open with its defaults line: %q", list.Account, lines[0])
		}
	}
}

func TestEveryEntryCarriesOneEffectNoteInTheCompanionFile(t *testing.T) {
	emitted := emit(t, starterSet(t))

	for _, list := range emitted.Lists {
		if len(list.Entries) == 0 {
			t.Fatalf("the %s list carries no entry", list.Account)
		}
		for _, item := range list.Entries {
			if item.Note() == "" {
				t.Fatalf("the entry %q carries no effect note", item.Text())
			}
			if strings.ContainsAny(item.Note(), "\n\r") {
				t.Fatalf("the effect note of %q is not one line: %q", item.Text(), item.Note())
			}
			if !strings.Contains(list.Notes, "- `"+item.Text()+"` — "+item.Note()) {
				t.Fatalf("the companion file carries no note for %q:\n%s", item.Text(), list.Notes)
			}
		}
		if bullets := strings.Count(list.Notes, "\n- `"); bullets != len(list.Entries) {
			t.Fatalf("the companion file of %s carries %d notes for %d entries", list.Account, bullets, len(list.Entries))
		}
	}
}

func TestTheProductBuiltOfflineInstallArgvIsAdmittedByTheEmittedEntry(t *testing.T) {
	manifest := starterSet(t)
	emitted, err := privilege.Emit(manifest, testResolver)
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	list, declared := emitted.List(rolemanifest.Manager)
	if !declared {
		t.Fatal("the emitted lists carry no manager's list")
	}

	packages := []string{"odh-hdfs", "odh-yarn", "odh-zookeeper"}
	command := entry.Entry{
		Command: entry.DnfPath,
		Arguments: append([]string{
			"-y", "--disablerepo=*", "--enablerepo=" + manifest.OfflineRepository, "install",
		}, packages...),
	}
	if !list.Admits(command.Text()) {
		t.Fatalf("the manager's list does not admit the argv the product builds: %q", command.Text())
	}
}

func TestNoEmittedArgumentTraversesAPath(t *testing.T) {
	manifest := starterSet(t)
	emitted, err := privilege.Emit(manifest, testResolver)
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}

	for _, list := range emitted.Lists {
		for _, item := range list.Entries {
			for _, argument := range item.Argv() {
				if strings.Contains(argument, "..") {
					t.Fatalf("the emitted entry %q carries the traversing argument %q", item.Text(), argument)
				}
			}
		}
	}
	for _, unit := range emitted.Units {
		if strings.Contains(unit.ExecStart, "..") {
			t.Fatalf("the actuator unit %s runs %q", unit.Unit, unit.ExecStart)
		}
	}
}

func TestEveryEmittedWildcardShapeIsDeclaredAndNoOtherShapeIsEmitted(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)

	want := []string{
		"bundle_subtree_install /opt/odh/bundles/hadoop-3.5.0/etc/*",
		"bundle_subtree_install /opt/odh/bundles/hadoop-3.5.0/systemd/*",
		"bundle_subtree_install /opt/odh/bundles/zookeeper-3.10.0/etc/*",
		"bundle_subtree_install /opt/odh/bundles/zookeeper-3.10.0/systemd/*",
		"bundle_subtree_install /opt/odh/bundles/hive-4.2.1/etc/*",
		"bundle_subtree_install /opt/odh/bundles/hive-4.2.1/systemd/*",
		"bundle_subtree_install /opt/odh/bundles/ranger-2.9.0/etc/*",
		"bundle_subtree_install /opt/odh/bundles/ranger-2.9.0/systemd/*",
		"bundle_subtree_install /opt/odh/bundles/trino-484/etc/*",
		"bundle_subtree_install /opt/odh/bundles/trino-484/systemd/*",
		"bundle_subtree_install /opt/odh/bundles/airflow-3.4.0/etc/*",
		"bundle_subtree_install /opt/odh/bundles/airflow-3.4.0/systemd/*",
		"variable_count_role_unit odh-datanode-*.service",
		"variable_count_role_unit odh-nodemanager-*.service",
		"variable_count_role_unit odh-trino-worker-*.service",
		"offline_repository_install --disablerepo=*",
		"offline_repository_install *",
	}

	got := map[string]bool{}
	for _, list := range emitted.Lists {
		for _, item := range list.Entries {
			for _, argument := range item.Command.Arguments {
				if !strings.ContainsAny(argument, "*?[]") {
					continue
				}
				position := ""
				switch {
				case item.Command.Command == entry.SystemctlPath:
					position = "variable_count_role_unit"
				case item.Command.Command == entry.DnfPath:
					position = "offline_repository_install"
				case strings.HasSuffix(argument, "/*") && strings.HasPrefix(argument, manifest.Roots.Payload+"/"):
					position = "bundle_subtree_install"
				}
				if position == "" {
					t.Fatalf("the emitted entry %q carries the wildcard argument %q, which is no declared shape", item.Text(), argument)
				}
				got[position+" "+argument] = true
			}
		}
	}

	shapes := make([]string, 0, len(got))
	for shape := range got {
		shapes = append(shapes, shape)
	}
	sort.Strings(shapes)
	sort.Strings(want)
	if strings.Join(shapes, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the emitted wildcard shapes are\n%s\nwant\n%s", strings.Join(shapes, "\n"), strings.Join(want, "\n"))
	}

	declaredPositions := map[string]bool{}
	for _, wildcard := range manifest.Wildcards {
		declaredPositions[wildcard.Position] = true
	}
	emittedPositions := map[string]bool{}
	for _, shape := range shapes {
		emittedPositions[strings.Fields(shape)[0]] = true
	}
	for position := range emittedPositions {
		if !declaredPositions[position] {
			t.Fatalf("the emitted shape %q is not declared in the role manifest", position)
		}
	}
	for position := range declaredPositions {
		if !emittedPositions[position] {
			t.Fatalf("the role manifest declares the position %q, which the generator never emits", position)
		}
	}
}

func TestAWildcardShapeTheManifestDoesNotDeclareIsRefused(t *testing.T) {
	manifest := starterSet(t)
	kept := make([]rolemanifest.Wildcard, 0, len(manifest.Wildcards))
	for _, wildcard := range manifest.Wildcards {
		if wildcard.Position == rolemanifest.PositionBundleSubtreeInstall {
			continue
		}
		kept = append(kept, wildcard)
	}
	manifest.Wildcards = kept

	_, err := privilege.Emit(manifest, testResolver)
	if err == nil {
		t.Fatal("the generator emitted a bundle subtree wildcard the role manifest no longer declares")
	}
	refusal, ok := err.(*privilege.Refusal)
	if !ok || refusal.Rule != privilege.RuleForbiddenWildcard {
		t.Fatalf("the refusal = %v, want %s", err, privilege.RuleForbiddenWildcard)
	}
}
