package t0_test

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
)

const (
	sysusersImage       = "odh-t0-sysusers"
	sysusersDeclaration = "../../contracts/host/sysusers/odh-manager.conf"
	sysusersFileName    = "odh-manager.conf"
	sysusersDirectory   = "/usr/lib/sysusers.d"
	sysusersAccount     = "odh-manager"
	sysusersHome        = "/var/lib/odh-manager"
	sysusersShell       = "/sbin/nologin"
	sysusersGecos       = "ODH Manager"

	sysusersExistingUID   = "4242"
	sysusersExistingHome  = "/srv/odh-manager"
	sysusersExistingShell = "/bin/bash"
)

func buildSysusersImage(t *testing.T) string {
	t.Helper()

	declaration, err := os.ReadFile(sysusersDeclaration)
	if err != nil {
		t.Fatalf("read the declaration the odh-manager package ships: %v", err)
	}
	dockerfile := "FROM " + preflightBase + "\nRUN dnf install -y -q systemd && dnf clean all\n" +
		"COPY " + sysusersFileName + " " + sysusersDirectory + "/" + sysusersFileName + "\n"
	return containertest.Build(t, sysusersImage, dockerfile, map[string]string{sysusersFileName: string(declaration)})
}

func applySysusers(t *testing.T, image string, script string) map[string]string {
	t.Helper()

	if _, err := exec.LookPath(containerEngine); err != nil {
		t.Fatalf("the account declaration needs %s on this machine: %v", containerEngine, err)
	}
	output, err := exec.Command(containerEngine, "run", "--rm", "--network", verifyNetwork,
		image, "sh", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("applying the declaration in a container failed: %v\n%s", err, output)
	}
	facts := map[string]string{}
	for _, line := range strings.Split(string(output), "\n") {
		tagged, carried := strings.CutPrefix(line, "record ")
		if !carried {
			continue
		}
		key, value, found := strings.Cut(tagged, "=")
		if !found {
			t.Fatalf("the container reported %q, want a record carrying key=value", line)
		}
		facts[key] = value
	}
	return facts
}

func sysusersRecord(t *testing.T, facts map[string]string, name string, fields int) []string {
	t.Helper()

	record := strings.Split(facts[name], ":")
	if len(record) != fields {
		t.Fatalf("the %s record = %q, want %d colon-separated fields", name, facts[name], fields)
	}
	return record
}

func TestTheManagerDeclarationCreatesTheAccountWhenItIsAbsent(t *testing.T) {
	image := buildSysusersImage(t)

	facts := applySysusers(t, image, `set -e
systemd-sysusers
echo "record passwd=$(getent passwd odh-manager || true)"
echo "record group=$(getent group odh-manager || true)"
echo "record home=$(if [ -e `+sysusersHome+` ]; then echo present; else echo absent; fi)"`)

	passwd := sysusersRecord(t, facts, "passwd", 7)
	group := sysusersRecord(t, facts, "group", 4)
	if passwd[0] != sysusersAccount || group[0] != sysusersAccount {
		t.Fatalf("the declaration created %q and %q, want the account and its group %s", facts["passwd"], facts["group"], sysusersAccount)
	}
	uid, err := strconv.Atoi(passwd[2])
	if err != nil || uid <= 0 || uid >= 1000 {
		t.Fatalf("the account uid = %q, want a system uid below 1000", passwd[2])
	}
	if passwd[3] != group[2] {
		t.Fatalf("the account primary gid = %q and the group gid = %q, want them equal", passwd[3], group[2])
	}
	if passwd[4] != sysusersGecos || passwd[5] != sysusersHome || passwd[6] != sysusersShell {
		t.Fatalf("the account = %q, want the declared %q, %q and %q", facts["passwd"], sysusersGecos, sysusersHome, sysusersShell)
	}
	if facts["home"] != "absent" {
		t.Fatalf("the declaration created the home directory %s, want the home value only", sysusersHome)
	}
}

func TestTheManagerDeclarationLeavesAnExistingAccountUntouched(t *testing.T) {
	image := buildSysusersImage(t)

	facts := applySysusers(t, image, fmt.Sprintf(`set -e
useradd --uid %s --home-dir %s --shell %s %s
before_passwd="$(getent passwd %s)"
before_group="$(getent group %s)"
systemd-sysusers
systemd-sysusers
echo "record before_passwd=$before_passwd"
echo "record after_passwd=$(getent passwd %s)"
echo "record before_group=$before_group"
echo "record after_group=$(getent group %s)"
echo "record home=$(if [ -e %s ]; then echo present; else echo absent; fi)"`,
		sysusersExistingUID, sysusersExistingHome, sysusersExistingShell, sysusersAccount,
		sysusersAccount, sysusersAccount, sysusersAccount, sysusersAccount, sysusersHome))

	if facts["after_passwd"] != facts["before_passwd"] {
		t.Fatalf("the account changed from %q to %q, want an existing account untouched", facts["before_passwd"], facts["after_passwd"])
	}
	if facts["after_group"] != facts["before_group"] {
		t.Fatalf("the group changed from %q to %q, want an existing group untouched", facts["before_group"], facts["after_group"])
	}
	passwd := sysusersRecord(t, facts, "after_passwd", 7)
	if passwd[2] != sysusersExistingUID || passwd[5] != sysusersExistingHome || passwd[6] != sysusersExistingShell {
		t.Fatalf("the existing account = %q, want the uid %s, home %s and shell %s it already carried", facts["after_passwd"], sysusersExistingUID, sysusersExistingHome, sysusersExistingShell)
	}
	if facts["home"] != "absent" {
		t.Fatalf("the declaration created the home directory %s for an existing account", sysusersHome)
	}
}
