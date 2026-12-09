package privilege_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func directoryEntries(t *testing.T, list privilege.List) []string {
	t.Helper()

	found := make([]string, 0, 32)
	for _, item := range list.Entries {
		if item.Command.Command != entry.InstallPath || item.Command.Arguments[0] != "-d" {
			continue
		}
		found = append(found, item.Text())
	}
	return found
}

func TestTheEmittedDirectoryEntriesAreOneLiteralSet(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, rolemanifest.Manager)

	want := []string{
		"/usr/bin/install -d -m 0700 -o odh-manager -g odh-manager /var/lib/odh-manager/bootstrap",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/airflow/airflow-scheduler/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/datanode/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/journalnode/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/namenode/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/nodemanager/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/resourcemanager/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/hive/hive-metastore/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/odh-agent/ca",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/odh-agent/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/odh-manager/ca",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/odh-manager/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/ranger/ranger-admin/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/trino/trino-worker/conf",
		"/usr/bin/install -d -m 0755 -o root -g root /etc/zookeeper/zookeeper-voter/conf",
		"/usr/bin/install -d -m 0750 -o odh-agent -g odh-agent /var/lib/odh-agent",
		"/usr/bin/install -d -m 0750 -o odh-agent -g odh-agent /var/log/odh-agent",
		"/usr/bin/install -d -m 0750 -o odh-airflow -g odh-airflow /var/log/odh-airflow",
		"/usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/lib/odh-hdfs",
		"/usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/log/odh-hdfs",
		"/usr/bin/install -d -m 0750 -o odh-hms -g odh-hms /var/log/odh-hms",
		"/usr/bin/install -d -m 0750 -o odh-manager -g odh-manager /var/log/odh-manager",
		"/usr/bin/install -d -m 0750 -o odh-ranger -g odh-ranger /var/log/odh-ranger",
		"/usr/bin/install -d -m 0750 -o odh-trino -g odh-trino /var/log/odh-trino",
		"/usr/bin/install -d -m 0750 -o odh-yarn -g odh-yarn /var/lib/odh-yarn",
		"/usr/bin/install -d -m 0750 -o odh-yarn -g odh-yarn /var/log/odh-yarn",
		"/usr/bin/install -d -m 0750 -o odh-zookeeper -g odh-zookeeper /var/log/odh-zookeeper",
	}

	got := directoryEntries(t, list)
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the emitted directory entries are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestNoEmittedDirectoryEntryCarriesAWildcard(t *testing.T) {
	emitted := emit(t, starterSet(t))

	for _, list := range emitted.Lists {
		for _, text := range directoryEntries(t, list) {
			if strings.ContainsAny(text, "*?[]") {
				t.Fatalf("the directory entry %q carries a wildcard", text)
			}
		}
	}
}

func TestTheConfigurationDirectoryIsRootOwnedAndTheLogAndHomeDirectoriesRoleOwned(t *testing.T) {
	configuration := privilege.DirectoryPlacementOf("config", "odh-hdfs", "odh-hdfs")
	if configuration.Owner != "root" || configuration.Group != "root" || configuration.Mode != "0755" {
		t.Fatalf("configuration placement = %+v", configuration)
	}
	if log := privilege.DirectoryState(privilege.DirectoryPlacementOf("log", "odh-yarn", "odh-yarn")); log != "odh-yarn:odh-yarn:750" {
		t.Fatalf("log directory state = %q", log)
	}
	if entry := privilege.DirectoryEntry(privilege.DirectoryPlacementOf("log", "odh-yarn", "odh-yarn"), "/var/log/odh-yarn"); entry.Text() != "/usr/bin/install -d -m 0750 -o odh-yarn -g odh-yarn /var/log/odh-yarn" {
		t.Fatalf("executed directory entry = %q", entry.Text())
	}
	if entry := privilege.DirectoryEntry(privilege.DirectoryPlacementOf("config", "odh-hdfs", "odh-hdfs"), "/etc/hadoop/namenode/conf"); entry.Text() != "/usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/namenode/conf" {
		t.Fatalf("executed configuration entry = %q", entry.Text())
	}
}
