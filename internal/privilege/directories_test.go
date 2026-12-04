package privilege_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
)

func TestTheConfigurationRootAndTheLocalLogRootCarryALiteralModeAndOwner(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, "a")

	requireLines(t, list.Sudoers,
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/odh/roles/*",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/log/odh/roles/*",
		"odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-airflow -g odh-airflow /var/log/odh/roles/*",
	)
}

func TestEveryEmittedDirectoryEntryCarriesItsWildcardOnlyOnTheLeaf(t *testing.T) {
	emitted := emit(t, starterSet(t))

	roots := []string{"/etc/odh/roles", "/var/lib/odh/roles", "/var/log/odh/roles", "/var/lib"}
	for _, list := range emitted.Lists {
		for _, item := range list.Entries {
			if item.Command.Command != "/usr/bin/install" || item.Command.Arguments[0] != "-d" {
				continue
			}
			arguments := item.Command.Arguments
			if len(arguments) != 8 {
				t.Fatalf("the directory entry %q does not carry a literal mode and owner", item.Text())
			}
			destination := arguments[len(arguments)-1]
			if !strings.HasSuffix(destination, "/*") {
				continue
			}
			literal := strings.TrimSuffix(destination, "/*")
			if !strings.HasPrefix(literal, "/") || strings.Contains(literal, "*") {
				t.Fatalf("the entry %q carries a wildcard above the leaf", item.Text())
			}
			declared := false
			for _, root := range roots {
				if literal == root {
					declared = true
				}
			}
			if !declared {
				t.Fatalf("the entry %q creates a directory under %q, which no declared root names", item.Text(), literal)
			}
		}
	}
}

func TestTheConfigurationRootIsOwnedByRootAndTheStateAndLogRootsByTheRoleAccount(t *testing.T) {
	configuration := privilege.PlacementOf("config", "odh-hdfs", "odh-hdfs")
	if configuration.Owner != "root" || configuration.Group != "root" || configuration.Mode != "0755" {
		t.Fatalf("configuration placement = %+v", configuration)
	}
	if state := privilege.DirectoryState(privilege.PlacementOf("state", "odh-hdfs", "odh-hdfs")); state != "odh-hdfs:odh-hdfs:750" {
		t.Fatalf("state directory state = %q", state)
	}
	if log := privilege.DirectoryState(privilege.PlacementOf("log", "odh-yarn", "odh-yarn")); log != "odh-yarn:odh-yarn:750" {
		t.Fatalf("log directory state = %q", log)
	}
	if entry := privilege.DirectoryEntry(privilege.PlacementOf("log", "odh-yarn", "odh-yarn"), "/var/log/odh/roles/cluster-a-nodemanager-nm1"); entry.Text() != "/usr/bin/install -d -m 0750 -o odh-yarn -g odh-yarn /var/log/odh/roles/cluster-a-nodemanager-nm1" {
		t.Fatalf("executed directory entry = %q", entry.Text())
	}
}
