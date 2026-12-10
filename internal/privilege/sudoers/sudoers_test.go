package sudoers_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
)

const listing = `Matching Defaults entries for odh-agent on node-a:
    !visiblepw, always_set_home, env_keep="COLORS DISPLAY HOSTNAME", secure_path=/sbin\:/bin, !requiretty

User odh-agent may run the following commands on node-a:
    (root) NOPASSWD: /usr/bin/systemctl start odh-datanode-*.service, /usr/bin/systemctl stop odh-datanode-*.service
    (root) NOPASSWD: /usr/bin/systemctl restart odh-namenode-nn1.service
    (root) /usr/bin/id
    (ALL : ALL) NOPASSWD: /usr/bin/whoami
`

func TestTheMatcherCarriesTheSudoersWildcardSemantics(t *testing.T) {
	cases := []struct {
		pattern string
		text    string
		want    bool
	}{
		{"/usr/bin/systemctl start odh-datanode-*.service", "/usr/bin/systemctl start odh-datanode-dn1.service", true},
		{"/usr/bin/systemctl start odh-datanode-*.service", "/usr/bin/systemctl start odh-datanode-a/b.service", true},
		{"/usr/bin/systemctl start odh-datanode-?.service", "/usr/bin/systemctl start odh-datanode-1.service", true},
		{"/usr/bin/systemctl start odh-datanode-?.service", "/usr/bin/systemctl start odh-datanode-12.service", false},
		{"/usr/bin/systemctl start odh-namenode-nn1.service", "/usr/bin/systemctl stop odh-namenode-nn1.service", false},
	}
	for _, item := range cases {
		if got := sudoers.Match(item.pattern, item.text); got != item.want {
			t.Fatalf("Match(%q, %q) = %v, want %v", item.pattern, item.text, got, item.want)
		}
	}
}

func TestTheListingParserReadsWhatSudoPrints(t *testing.T) {
	parsed, err := sudoers.ParseListing(listing)
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}
	if len(parsed.Grants) != 5 {
		t.Fatalf("grants = %d, want the five printed command specifications: %+v", len(parsed.Grants), parsed.Grants)
	}
	if parsed.Grants[0].Command != "/usr/bin/systemctl start odh-datanode-*.service" {
		t.Fatalf("first command = %q", parsed.Grants[0].Command)
	}
	if parsed.Grants[1].Command != "/usr/bin/systemctl stop odh-datanode-*.service" {
		t.Fatalf("second command = %q", parsed.Grants[1].Command)
	}
	if !parsed.Admits("/usr/bin/systemctl stop odh-datanode-dn7.service") {
		t.Fatal("the second command of the printed list lost the NOPASSWD tag its line carries")
	}
	if parsed.Grants[0].Runas != "root" || parsed.Grants[4].Runas != "ALL : ALL" {
		t.Fatalf("runas specifications = %q and %q", parsed.Grants[0].Runas, parsed.Grants[4].Runas)
	}
}

func TestAnEntryIsPresentOnlyWhenTheListingGrantsItAsRootWithoutAPassword(t *testing.T) {
	parsed, err := sudoers.ParseListing(listing)
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	present := []string{
		"/usr/bin/systemctl start odh-datanode-dn1.service",
		"/usr/bin/systemctl restart odh-namenode-nn1.service",
		"/usr/bin/whoami",
	}
	for _, entry := range present {
		if !parsed.Admits(entry) {
			t.Fatalf("the listing does not admit %q", entry)
		}
	}

	absent := []string{
		"/usr/bin/systemctl restart odh-namenode-nn2.service",
		"/usr/bin/id",
		"/usr/bin/systemctl start odh-namenode-nn1.service",
	}
	for _, entry := range absent {
		if parsed.Admits(entry) {
			t.Fatalf("the listing was read as admitting %q", entry)
		}
	}
}

func TestAGrantIsCoverageWhenItRunsAsOneNamedAccountWithoutAPassword(t *testing.T) {
	parsed, err := sudoers.ParseListing("User odh-agent may run the following commands on node-a:\n" +
		"    (odh-zookeeper) NOPASSWD: /opt/odh/bundles/zookeeper-3.10.0/zookeeper/bin/zkServer.sh --config /etc/zookeeper/zookeeper-voter/conf stop\n" +
		"    (odh-zookeeper) /usr/bin/id\n")
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}

	stop := "/opt/odh/bundles/zookeeper-3.10.0/zookeeper/bin/zkServer.sh --config /etc/zookeeper/zookeeper-voter/conf stop"
	if !parsed.Admits(stop) {
		t.Fatalf("the listing does not admit %q as the account the entry declares", stop)
	}
	if got := parsed.Admitted(); len(got) != 1 || got[0] != stop {
		t.Fatalf("admitted = %+v, want only the passwordless grant", got)
	}
}

func TestAGrantThatCannotBeReasonedAboutIsNeverCoverage(t *testing.T) {
	cases := map[string]string{
		"a list of run-as identities":                     "    (odh-hdfs, root) NOPASSWD: /usr/bin/systemctl start odh-namenode-nn1.service\n",
		"a wildcarded executable":                         "    (root) NOPASSWD: /usr/bin/* start odh-namenode-nn1.service\n",
		"a negated command":                               "    (root) NOPASSWD: !/usr/bin/systemctl start odh-namenode-nn1.service\n",
		"a command list separator":                        "    (root) NOPASSWD: /usr/bin/systemctl start odh-namenode-nn1.service,/usr/bin/id\n",
		"a privilege line without a run-as specification": "    NOPASSWD: /usr/bin/systemctl start odh-namenode-nn1.service\n",
	}
	for name, line := range cases {
		parsed, err := sudoers.ParseListing("User odh-agent may run the following commands on node-a:\n" + line)
		if err == nil && parsed.Admits("/usr/bin/systemctl start odh-namenode-nn1.service") {
			t.Fatalf("%s was read as coverage", name)
		}
		if err != nil && !strings.Contains(err.Error(), "sudoers:") {
			t.Fatalf("%s refused with an unexpected error: %v", name, err)
		}
	}
}

func TestAnEmptyListingGrantsNothing(t *testing.T) {
	parsed, err := sudoers.ParseListing("")
	if err != nil {
		t.Fatalf("parse the empty listing: %v", err)
	}
	if len(parsed.Grants) != 0 {
		t.Fatalf("grants = %+v, want none", parsed.Grants)
	}
	if parsed.Admits("/usr/bin/systemctl start odh-namenode-nn1.service") {
		t.Fatal("an empty listing was read as coverage")
	}
}

func TestOnlyADenialSudoItselfWroteIsAPolicyRefusal(t *testing.T) {
	refusals := []string{
		"sudo: a password is required\n",
		"Sorry, user odh-agent is not allowed to execute '/usr/bin/systemctl start odh-namenode-nn1.service' as root on node-a.\n",
		"sudo: no tty present and no askpass program specified\n",
		"odh-agent is not in the sudoers file.  This incident will be reported.\nsudo: a password is required\n",
	}
	for _, stderr := range refusals {
		if !sudoers.Refused(stderr) {
			t.Fatalf("a denial sudo wrote was not classified as a policy refusal: %q", stderr)
		}
	}

	failures := []string{
		"Failed to start odh-namenode-nn1.service: Unit not found.\n",
		"install: cannot create directory '/var/lib/odh/roles/x': Permission denied\n",
		"error: a password is required to read the keystore\n",
		"this incident will be reported by the service itself\n",
	}
	for _, stderr := range failures {
		if sudoers.Refused(stderr) {
			t.Fatalf("a failure that merely resembles a denial was classified as a policy refusal: %q", stderr)
		}
	}
}

func TestOnlyGrantsThatRunAsRootWithoutAPasswordAreAdmitted(t *testing.T) {
	parsed, err := sudoers.ParseListing(listing)
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}
	want := []string{
		"/usr/bin/systemctl start odh-datanode-*.service",
		"/usr/bin/systemctl stop odh-datanode-*.service",
		"/usr/bin/systemctl restart odh-namenode-nn1.service",
		"/usr/bin/whoami",
	}
	if strings.Join(parsed.Admitted(), "\n") != strings.Join(want, "\n") {
		t.Fatalf("admitted = %+v, want %+v", parsed.Admitted(), want)
	}
	if sudoers.Admits([]string{"/usr/bin/* start odh-namenode-nn1.service"}, "/usr/bin/systemctl start odh-namenode-nn1.service") {
		t.Fatal("a wildcarded executable was read as coverage")
	}
	if !sudoers.Admits(want, "/usr/bin/systemctl stop odh-datanode-dn9.service") {
		t.Fatal("an admitted wildcard entry did not cover a concrete unit")
	}
}

func TestTheListingParserUndoesTheEscapesSudoPrintsInAnArgument(t *testing.T) {
	printed := `User odh-manager may run the following commands on node-a:
    (root) NOPASSWD: /usr/bin/dnf -y --disablerepo\=* --enablerepo\=odh-offline install *
    (root) NOPASSWD: /usr/bin/echo a\,b c\:d e\#f g\!h
`

	parsed, err := sudoers.ParseListing(printed)
	if err != nil {
		t.Fatalf("parse the listing: %v", err)
	}
	if parsed.Grants[0].Command != "/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *" {
		t.Fatalf("first command = %q, want the argument text sudo matched", parsed.Grants[0].Command)
	}
	if !parsed.Admits("/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install hadoop") {
		t.Fatal("the printed entry does not cover the argv it was written for")
	}
	if parsed.Grants[1].Command != "/usr/bin/echo a,b c:d e#f g!h" {
		t.Fatalf("second command = %q, want the escaped characters restored", parsed.Grants[1].Command)
	}
	if sudoers.Admits([]string{parsed.Grants[1].Command}, "/usr/bin/echo a,b c:d e#f g!h extra") {
		t.Fatal("the restored entry widened into an argument it was not written for")
	}
}

func TestTheGuardAdmitsWhatSudoAdmitsForOneTrailingWildcard(t *testing.T) {
	granted := []string{"/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *"}

	admitted := []string{
		"/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install odh-hdfs",
		"/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install odh-hdfs odh-yarn odh-zookeeper",
		"/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install odh-hdfs --nodocs",
		"/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install ../../etc/shadow",
	}
	for _, required := range admitted {
		if !sudoers.Admits(granted, required) {
			t.Fatalf("the guard refuses %q, which sudo 1.9.17p2 admits through one trailing wildcard", required)
		}
	}

	refused := []string{
		"/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-other install odh-hdfs",
		"/usr/bin/dnf -y --enablerepo=odh-offline install odh-hdfs",
		"/usr/bin/rpm -i odh-hdfs",
	}
	for _, required := range refused {
		if sudoers.Admits(granted, required) {
			t.Fatalf("the guard admits %q, which the granted entry does not cover", required)
		}
	}
}
