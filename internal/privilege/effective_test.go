package privilege_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const listing = `Matching Defaults entries for odh-manager on node-a:
    !requiretty

User odh-manager may run the following commands on node-a:
    (root) NOPASSWD: /usr/bin/systemctl start odh-agent.service
    (root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-agent -g odh-agent /var/lib/odh-agent, /usr/bin/systemctl daemon-reload
    (root) /usr/bin/systemctl status odh-agent.service
    (ALL : ALL) NOPASSWD: /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *
    (root) PASSWD: /usr/sbin/useradd --system odh-hdfs
`

func parsedListing(t *testing.T) sudoers.Listing {
	t.Helper()

	parsed, err := sudoers.ParseListing(listing)
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}
	return parsed
}

func TestTheComparisonNamesEveryMissingLineOfTheRequiredSet(t *testing.T) {
	required := []string{
		"/usr/bin/systemctl start odh-agent.service",
		"/usr/bin/systemctl start odh-agent-enroll.service",
		"/usr/bin/install -m 0400 -o odh-agent -g odh-agent /var/lib/odh-manager/bootstrap/enrollment-token /var/lib/odh-agent/enrollment-token",
		"/usr/bin/systemctl daemon-reload",
	}

	comparison := privilege.Compare("odh-manager", required, parsedListing(t))
	if comparison.Account != "odh-manager" {
		t.Fatalf("account = %q, want the list the entries belong to", comparison.Account)
	}
	if len(comparison.Required) != len(required) {
		t.Fatalf("required = %v, want the compared set", comparison.Required)
	}

	want := []string{
		"/usr/bin/systemctl start odh-agent-enroll.service",
		"/usr/bin/install -m 0400 -o odh-agent -g odh-agent /var/lib/odh-manager/bootstrap/enrollment-token /var/lib/odh-agent/enrollment-token",
	}
	if len(comparison.Missing) != len(want) {
		t.Fatalf("missing = %+v, want %d lines", comparison.Missing, len(want))
	}
	for index, missing := range comparison.Missing {
		if missing.Entry != want[index] || missing.Account != "odh-manager" {
			t.Fatalf("missing[%d] = %+v, want %q on the odh-manager list", index, missing, want[index])
		}
	}
	if comparison.Covers() {
		t.Fatal("a comparison with a missing line reports full coverage")
	}
	if lines := comparison.Lines(); len(lines) != 2 || lines[0] != want[0] {
		t.Fatalf("lines = %v, want the missing entry texts", lines)
	}
}

func TestAComparisonWithNothingMissingCoversTheRequiredSet(t *testing.T) {
	comparison := privilege.Compare("odh-manager", []string{"/usr/bin/systemctl daemon-reload"}, parsedListing(t))
	if len(comparison.Missing) != 0 || !comparison.Covers() {
		t.Fatalf("comparison = %+v, want full coverage", comparison)
	}
}

func TestAHostThatMayNotRunSudoCoversNothing(t *testing.T) {
	parsed, err := sudoers.ParseListing("User odh-manager is not allowed to run sudo on node-a.\n")
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	comparison := privilege.Compare("odh-manager", []string{"/usr/bin/systemctl start odh-agent.service"}, parsed)
	if comparison.Covers() {
		t.Fatal("a listing without privileges covers a required line")
	}
}

func TestAnEmittedListAdmitsOnlyTheCommandLinesItDeclares(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list, declared := emitted.List(rolemanifest.Manager)
	if !declared {
		t.Fatal("the emitted lists carry no manager's list")
	}

	admitted := []string{
		"/usr/bin/systemctl start odh-agent-enroll.service",
		"/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install odh-agent",
		"/usr/bin/install -m 0400 -o odh-agent -g odh-agent /var/lib/odh-manager/bootstrap/enrollment-token /var/lib/odh-agent/enrollment-token",
	}
	for _, command := range admitted {
		if !list.Admits(command) {
			t.Fatalf("the manager's list refuses %q", command)
		}
	}

	refused := []string{
		"/usr/bin/systemctl start odh-manager.service; id",
		"/usr/sbin/useradd --system odh-manager",
		"/usr/bin/systemctl start /etc/systemd/system/odh-agent-enroll.service",
	}
	for _, command := range refused {
		if list.Admits(command) {
			t.Fatalf("the manager's list admits %q", command)
		}
	}

	if _, declared := emitted.List("operator"); declared {
		t.Fatal("the emitted lists carry a list for an account key the manifest does not declare")
	}
}
