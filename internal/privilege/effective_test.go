package privilege_test

import (
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
)

const listing = `Matching Defaults entries for odh-manager on node-a:
    !requiretty

User odh-manager may run the following commands on node-a:
    (root) NOPASSWD: /usr/bin/systemctl start odh-agent.service
    (root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-agent -g odh-agent /var/lib/odh/agent, /usr/bin/systemctl daemon-reload
    (root) /usr/bin/systemctl status odh-agent.service
    (ALL : ALL) NOPASSWD: /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *
    (root) PASSWD: /usr/sbin/useradd --system odh-hdfs
`

func TestTheListingParserReadsEveryAdmittedCommandOfTheEffectivePrivileges(t *testing.T) {
	effective, err := privilege.ParseListing(listing)
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	admitted := []string{
		"/usr/bin/systemctl start odh-agent.service",
		"/usr/bin/install -d -m 0750 -o odh-agent -g odh-agent /var/lib/odh/agent",
		"/usr/bin/systemctl daemon-reload",
		"/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install odh-agent",
	}
	for _, command := range admitted {
		if !effective.Admits(command) {
			t.Fatalf("the effective privileges refuse %q", command)
		}
	}

	refused := []string{
		"/usr/bin/systemctl status odh-agent.service",
		"/usr/sbin/useradd --system odh-hdfs",
		"/usr/bin/systemctl start odh-manager.service",
	}
	for _, command := range refused {
		if effective.Admits(command) {
			t.Fatalf("the effective privileges admit %q", command)
		}
	}
}

func TestAnEntryWithoutArgumentsAdmitsEveryArgumentVectorOfItsCommand(t *testing.T) {
	effective, err := privilege.ParseListing("    (root) NOPASSWD: /usr/bin/systemctl\n")
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	if !effective.Admits("/usr/bin/systemctl start odh-agent.service") {
		t.Fatal("an entry without arguments refuses an argument vector of its own command")
	}
	if effective.Admits("/usr/bin/systemctll start odh-agent.service") {
		t.Fatal("an entry without arguments admits a different command")
	}
}

func TestAnEntryThatForbidsArgumentsAdmitsOnlyTheBareCommand(t *testing.T) {
	effective, err := privilege.ParseListing("    (root) NOPASSWD: /usr/bin/systemctl \"\"\n")
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	if !effective.Admits("/usr/bin/systemctl") {
		t.Fatal("the entry refuses the bare command it names")
	}
	if effective.Admits("/usr/bin/systemctl start odh-agent.service") {
		t.Fatal("the entry admits an argument vector")
	}
}

func TestAWrappedPrivilegeLineIsReadAsOneEntry(t *testing.T) {
	effective, err := privilege.ParseListing("User odh-manager may run the following commands on node-a:\n    (root) NOPASSWD: /usr/bin/install -m 0640 -o odh-agent -g odh-agent\n        /var/lib/odh-manager/bootstrap/agent.yaml /etc/odh/agent.yaml\n")
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	if !effective.Admits("/usr/bin/install -m 0640 -o odh-agent -g odh-agent /var/lib/odh-manager/bootstrap/agent.yaml /etc/odh/agent.yaml") {
		t.Fatal("the wrapped entry does not admit the command it names")
	}
}

func TestAHostThatMayNotRunSudoAdmitsNothing(t *testing.T) {
	effective, err := privilege.ParseListing("User odh-manager is not allowed to run sudo on node-a.\n")
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	if effective.Admits("/usr/bin/systemctl start odh-agent.service") {
		t.Fatal("a listing without privileges admits a command")
	}
}

func TestAMalformedPrivilegeLineIsRefused(t *testing.T) {
	_, err := privilege.ParseListing("    (root NOPASSWD: /usr/bin/systemctl start odh-agent.service\n")
	var refusal *privilege.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error = %v, want a privilege refusal", err)
	}
	if refusal.Rule != privilege.RuleUnparsableListing {
		t.Fatalf("refusal rule = %q, want %q", refusal.Rule, privilege.RuleUnparsableListing)
	}
}

func TestTheComparisonNamesEveryMissingLineOfTheRequiredSet(t *testing.T) {
	effective, err := privilege.ParseListing(listing)
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	required := []string{
		"/usr/bin/systemctl start odh-agent.service",
		"/usr/bin/systemctl start odh-agent-enroll.service",
		"/usr/bin/install -m 0400 -o odh-agent -g odh-agent /var/lib/odh-manager/bootstrap/enrollment-token /var/lib/odh/agent/enrollment-token",
		"/usr/bin/systemctl daemon-reload",
	}

	comparison := privilege.Compare("odh-manager", required, effective)
	if comparison.Account != "odh-manager" {
		t.Fatalf("account = %q, want the list the entries belong to", comparison.Account)
	}
	if len(comparison.Required) != len(required) {
		t.Fatalf("required = %v, want the compared set", comparison.Required)
	}

	want := []string{
		"/usr/bin/systemctl start odh-agent-enroll.service",
		"/usr/bin/install -m 0400 -o odh-agent -g odh-agent /var/lib/odh-manager/bootstrap/enrollment-token /var/lib/odh/agent/enrollment-token",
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
}

func TestAComparisonWithNothingMissingCoversTheRequiredSet(t *testing.T) {
	effective, err := privilege.ParseListing(listing)
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	comparison := privilege.Compare("odh-manager", []string{"/usr/bin/systemctl daemon-reload"}, effective)
	if len(comparison.Missing) != 0 || !comparison.Covers() {
		t.Fatalf("comparison = %+v, want full coverage", comparison)
	}
}
