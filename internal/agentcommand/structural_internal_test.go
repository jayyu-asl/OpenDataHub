package agentcommand

import (
	"strings"
	"testing"
)

func TestTheDispatchedVectorIsBoundedStructurallyAndNotByItsCharacters(t *testing.T) {
	admitted := [][]string{
		{"/usr/bin/dnf", "-y", "--disablerepo=*", "--enablerepo=odh-offline", "install", "hadoop"},
		{"/usr/bin/install", "-m", "0644", "/opt/odh/bundles/hadoop-3.5.0/etc/core-site.xml", "/etc/hadoop/namenode/conf/"},
		{"/usr/bin/systemctl", "daemon-reload"},
	}
	for _, argv := range admitted {
		if !structural(argv) {
			t.Fatalf("%q = not structural, want the reviewed entry dispatched", strings.Join(argv, " "))
		}
	}

	sixtyFive := make([]string, 65)
	for index := range sixtyFive {
		sixtyFive[index] = "argument"
	}
	refused := map[string][]string{
		"no argument vector": nil,
		"an empty argument":  {"/usr/bin/cat", ""},
		"sixty-five entries": sixtyFive,
		"an oversized token": {"/usr/bin/cat", strings.Repeat("a", maxArgument+1)},
	}
	for name, argv := range refused {
		if structural(argv) {
			t.Fatalf("%s = structural, want a structural refusal", name)
		}
	}
}
