package steprun

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

const germanDenial = "sudo: Ein Passwort ist notwendig\n"

type privilegedRoute struct {
	attempt  sshroute.Result
	probe    sshroute.Result
	probeErr error
	listing  sshroute.Result
	asked    [][]string
}

func (r *privilegedRoute) Run(_ context.Context, argv []string, _ []byte) (sshroute.Result, error) {
	r.asked = append(r.asked, argv)
	switch {
	case len(argv) == 3 && argv[2] == listingArgv:
		return r.listing, nil
	case len(argv) > 3 && argv[2] == "-l" && argv[3] == "--":
		return r.probe, r.probeErr
	}
	return r.attempt, nil
}

func (r *privilegedRoute) Close() error { return nil }

func runnerFor(route Route, commands ...entry.Entry) *Runner {
	list := privilege.List{Account: "odh-manager", Entries: []privilege.Entry{}}
	for _, command := range commands {
		list.Entries = append(list.Entries, privilege.Entry{Command: command})
	}
	return &Runner{Route: route, List: list}
}

func TestALocalizedDenialIsClassifiedByTheProbeAndNotBySudosText(t *testing.T) {
	command := entry.Systemctl("restart", "odh-namenode-nn1.service")
	cases := []struct {
		name        string
		probe       sshroute.Result
		probeErr    error
		want        string
		wantCommand string
	}{
		{name: "the probe is refused", probe: sshroute.Result{ExitCode: 1}, want: effect.RefusalPolicyRefused, wantCommand: command.Text()},
		{name: "the probe permits the entry", probe: sshroute.Result{ExitCode: 0}, want: effect.RefusalCommandFailed},
		{name: "the probe cannot answer", probeErr: errors.New("sshroute: the remote command did not start"), want: effect.RefusalCommandFailed},
	}
	for _, item := range cases {
		route := &privilegedRoute{
			attempt:  sshroute.Result{ExitCode: 1, Stderr: germanDenial},
			probe:    item.probe,
			probeErr: item.probeErr,
		}

		result, refusal := runnerFor(route, command).Privileged(context.Background(), command)
		if refusal == nil {
			t.Fatalf("%s: a failed command was recorded as a permitted command", item.name)
		}
		if refusal.RefusalKind != item.want {
			t.Fatalf("%s: refusal kind = %q, want %q", item.name, refusal.RefusalKind, item.want)
		}
		if refusal.Command != item.wantCommand {
			t.Fatalf("%s: refusal names %q, want %q", item.name, refusal.Command, item.wantCommand)
		}
		if item.want != effect.RefusalPolicyRefused {
			if refusal.MissingList != "" || len(refusal.Missing) != 0 {
				t.Fatalf("%s: refusal = %+v, want no privilege gap for a permitted entry", item.name, refusal)
			}
			continue
		}
		if refusal.MissingList != "odh-manager" {
			t.Fatalf("%s: refusal names list %q, want the list the entry belongs to", item.name, refusal.MissingList)
		}
		if len(refusal.Missing) != 1 || refusal.Missing[0] != command.Text() {
			t.Fatalf("%s: missing = %+v, want the attempted entry", item.name, refusal.Missing)
		}
		if result.ExitCode != 1 {
			t.Fatalf("%s: the executed result = %+v, want the exit the route reported", item.name, result)
		}
		if len(route.asked) != 2 {
			t.Fatalf("%s: commands run = %d, want the entry and exactly one probe", item.name, len(route.asked))
		}
		if got := strings.Join(route.asked[0], " "); got != strings.Join(command.SudoArgv(), " ") {
			t.Fatalf("%s: the executed command line = %q, want the reviewed entry %q", item.name, got, strings.Join(command.SudoArgv(), " "))
		}
		if got := strings.Join(route.asked[1], " "); got != "/usr/bin/sudo -n -l -- "+command.Text() {
			t.Fatalf("%s: the probe = %q", item.name, got)
		}
	}
}

func TestAnEntryTheListDoesNotEmitIsRefusedBeforeTheRouteRunsIt(t *testing.T) {
	command := entry.Systemctl("restart", "odh-namenode-nn1.service")
	route := &privilegedRoute{}

	_, refusal := runnerFor(route).Privileged(context.Background(), command)
	if refusal == nil {
		t.Fatal("an entry the emitted list does not carry was recorded as a permitted command")
	}
	if refusal.RefusalKind != effect.RefusalPolicyRefused || refusal.Reason != ReasonEntryNotEmitted {
		t.Fatalf("refusal = %+v, want a policy refusal naming the unemitted entry", refusal)
	}
	if refusal.Command != command.Text() || refusal.MissingList != "odh-manager" {
		t.Fatalf("refusal names %q and list %q, want the attempted entry and its list", refusal.Command, refusal.MissingList)
	}
	if len(refusal.Missing) != 1 || refusal.Missing[0] != command.Text() {
		t.Fatalf("missing = %+v, want the attempted entry", refusal.Missing)
	}
	if len(route.asked) != 0 {
		t.Fatalf("commands run = %v, want none for an entry the list does not emit", route.asked)
	}
}

func TestAnUnreadableListingIsAPolicyRefusalNamingTheListing(t *testing.T) {
	route := &privilegedRoute{listing: sshroute.Result{ExitCode: 1, Stderr: "sudo: a password is required"}}

	_, refusal := runnerFor(route).Listing(context.Background(), []string{entry.Systemctl("restart", "odh-namenode-nn1.service").Text()})
	if refusal == nil {
		t.Fatal("an unreadable listing was recorded as covering the required entries")
	}
	if refusal.RefusalKind != effect.RefusalPolicyRefused || refusal.Reason != ReasonListingRefused {
		t.Fatalf("refusal = %+v, want a policy refusal naming the unreadable listing", refusal)
	}
	if refusal.Command != listingText || refusal.MissingList != "odh-manager" {
		t.Fatalf("refusal names %q and list %q, want the listing command and its list", refusal.Command, refusal.MissingList)
	}
	if refusal.Missing == nil || len(refusal.Missing) != 0 {
		t.Fatalf("missing = %+v, want an empty list the refusal still carries", refusal.Missing)
	}
}

func TestAListingThatDoesNotCoverTheRequiredEntriesNamesThem(t *testing.T) {
	command := entry.Systemctl("restart", "odh-namenode-nn1.service")
	route := &privilegedRoute{listing: sshroute.Result{Stdout: "User odh-manager may run the following commands on node-a:\n    (root) NOPASSWD: /usr/bin/true\n"}}

	comparison, refusal := runnerFor(route, command).Listing(context.Background(), []string{command.Text()})
	if refusal == nil {
		t.Fatal("a listing that covers nothing was recorded as covering the required entries")
	}
	if refusal.RefusalKind != effect.RefusalPolicyRefused || refusal.Reason != ReasonPrivilegesMissing {
		t.Fatalf("refusal = %+v, want a policy refusal naming the missing privileges", refusal)
	}
	if len(refusal.Missing) != 1 || refusal.Missing[0] != command.Text() {
		t.Fatalf("missing = %+v, want the uncovered entry", refusal.Missing)
	}
	if comparison.Covers() {
		t.Fatalf("comparison = %+v, want the uncovered entry reported", comparison)
	}
}

func TestACoveredListingIsNoRefusal(t *testing.T) {
	command := entry.Systemctl("restart", "odh-namenode-nn1.service")
	route := &privilegedRoute{listing: sshroute.Result{Stdout: "User odh-manager may run the following commands on node-a:\n    (root) NOPASSWD: " + command.Text() + "\n"}}

	comparison, refusal := runnerFor(route, command).Listing(context.Background(), []string{command.Text()})
	if refusal != nil {
		t.Fatalf("refusal = %+v, want none for a listing that covers the required entries", refusal)
	}
	if !comparison.Covers() {
		t.Fatalf("comparison = %+v, want the listing to cover the required entries", comparison)
	}
}

func TestATargetsPolicyRefusalBecomesOneStepRefusal(t *testing.T) {
	refused := &adapter.PolicyRefusal{Command: "/usr/bin/systemctl stop odh-zookeeper-voter-zk2.service", List: "odh-agent"}
	step := PolicyRefused(refused)

	if step.Outcome != effect.OutcomeFailed || step.RefusalKind != effect.RefusalPolicyRefused || !step.Stop {
		t.Fatalf("step = %+v, want a stopping policy refusal", step)
	}
	if step.Command != refused.Command || step.MissingList != refused.List {
		t.Fatalf("step = %+v, want the command and the list the target named", step)
	}
	if len(step.Missing) != 1 || step.Missing[0] != refused.Command {
		t.Fatalf("step = %+v, want the refused command as the one missing entry", step)
	}
}
