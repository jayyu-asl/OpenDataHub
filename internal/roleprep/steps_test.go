package roleprep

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
		session := &runner{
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

		_, refusal := session.privileged(context.Background(), command)
		if refusal == nil {
			t.Fatalf("%s: a failed command was recorded as a permitted command", item.name)
		}
		if refusal.refusalKind != item.want {
			t.Fatalf("%s: refusal kind = %q, want %q", item.name, refusal.refusalKind, item.want)
		}
		if refusal.command != item.wantCommand {
			t.Fatalf("%s: refusal names %q, want %q", item.name, refusal.command, item.wantCommand)
		}
		if len(route.asked) != 2 {
			t.Fatalf("%s: commands run = %d, want the entry and exactly one probe", item.name, len(route.asked))
		}
		if got := strings.Join(route.asked[0], " "); got != strings.Join(command.SudoArgv(), " ") {
			t.Fatalf("%s: the executed command line = %q, want the reviewed entry", item.name, got)
		}
		if got := strings.Join(route.asked[1], " "); got != "/usr/bin/sudo -n -l -- "+command.Text() {
			t.Fatalf("%s: the probe = %q", item.name, got)
		}
	}
}
