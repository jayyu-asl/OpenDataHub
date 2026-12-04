package bootstrap

import (
	"context"
	"errors"
	"strings"
	"testing"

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
	asked    [][]string
}

func (r *privilegedRoute) Run(_ context.Context, argv []string, _ []byte) (sshroute.Result, error) {
	r.asked = append(r.asked, argv)
	if len(argv) > 3 && argv[2] == "-l" && argv[3] == "--" {
		return r.probe, r.probeErr
	}
	return r.attempt, nil
}

func (r *privilegedRoute) Close() error { return nil }

func refusingRunner(route Route, command entry.Entry) *runner {
	return &runner{
		route: route,
		list: privilege.List{
			Principal: privilege.PrincipalA,
			Account:   "odh-manager",
			Entries: []privilege.Entry{{
				Principal: privilege.PrincipalA,
				Account:   "odh-manager",
				Command:   command,
			}},
		},
	}
}

func TestALocalizedDenialWhoseProbeIsRefusedIsAPolicyRefusal(t *testing.T) {
	command := entry.Systemctl("restart", "odh-namenode-nn1.service")
	route := &privilegedRoute{
		attempt: sshroute.Result{ExitCode: 1, Stderr: germanDenial},
		probe:   sshroute.Result{ExitCode: 1, Stderr: germanDenial},
	}

	result, refusal := refusingRunner(route, command).privileged(context.Background(), command)
	if refusal == nil {
		t.Fatal("a refused entry was recorded as a permitted command")
	}
	if refusal.refusalKind != effect.RefusalPolicyRefused || refusal.reason != ReasonPrivilegesMissing {
		t.Fatalf("refusal = %+v, want a policy refusal naming the missing privileges", refusal)
	}
	if refusal.command != command.Text() || refusal.missingList != "odh-manager" {
		t.Fatalf("refusal names %q and list %q, want the attempted entry and the list it belongs to", refusal.command, refusal.missingList)
	}
	if len(refusal.missing) != 1 || refusal.missing[0] != command.Text() {
		t.Fatalf("missing = %+v, want the attempted entry", refusal.missing)
	}
	if result.ExitCode != 1 {
		t.Fatalf("the executed result = %+v, want the exit the route reported", result)
	}
	if len(route.asked) != 2 {
		t.Fatalf("commands run = %d, want the entry and exactly one probe", len(route.asked))
	}
	if got := strings.Join(route.asked[0], " "); got != strings.Join(command.SudoArgv(), " ") {
		t.Fatalf("the executed command line = %q, want the reviewed entry %q", got, strings.Join(command.SudoArgv(), " "))
	}
	if got := strings.Join(route.asked[1], " "); got != "/usr/bin/sudo -n -l -- "+command.Text() {
		t.Fatalf("the probe = %q", got)
	}
}

func TestTheSameLocalizedDenialStaysACommandFailureWhenTheProbePermitsTheEntry(t *testing.T) {
	command := entry.Systemctl("restart", "odh-namenode-nn1.service")
	route := &privilegedRoute{
		attempt: sshroute.Result{ExitCode: 1, Stderr: germanDenial},
		probe:   sshroute.Result{ExitCode: 0},
	}

	_, refusal := refusingRunner(route, command).privileged(context.Background(), command)
	if refusal == nil {
		t.Fatal("a failed command was recorded as a permitted command")
	}
	if refusal.refusalKind != effect.RefusalCommandFailed {
		t.Fatalf("refusal = %+v, want a command failure for a permitted entry", refusal)
	}
	if refusal.command != "" || refusal.missingList != "" {
		t.Fatalf("a command failure names %q and list %q, want no privilege gap", refusal.command, refusal.missingList)
	}
}

func TestAProbeThatCannotAnswerStaysACommandFailure(t *testing.T) {
	command := entry.Systemctl("restart", "odh-namenode-nn1.service")
	route := &privilegedRoute{
		attempt:  sshroute.Result{ExitCode: 1, Stderr: germanDenial},
		probeErr: errors.New("sshroute: the remote command did not start"),
	}

	_, refusal := refusingRunner(route, command).privileged(context.Background(), command)
	if refusal == nil {
		t.Fatal("a failed command was recorded as a permitted command")
	}
	if refusal.refusalKind != effect.RefusalCommandFailed {
		t.Fatalf("refusal = %+v, want a command failure for an unanswered probe", refusal)
	}
	if len(route.asked) != 2 {
		t.Fatalf("commands run = %d, want the entry and exactly one probe", len(route.asked))
	}
}
