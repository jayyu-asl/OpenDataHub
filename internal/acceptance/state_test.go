package acceptance

import (
	"context"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

type stubHost struct {
	answers map[string]sshroute.Result
}

func (s *stubHost) Exec(_ context.Context, _ string, _ []byte, argv []string) (sshroute.Result, error) {
	return s.answers[strings.Join(argv, " ")], nil
}

func (s *stubHost) Stage(string, []byte) {}

func (s *stubHost) InstallFile(string, string, []byte, string) {}

func (s *stubHost) AccountOf(string) string { return "" }

func hostAnswering(answers map[string]sshroute.Result) *stubHost {
	return &stubHost{answers: answers}
}

func unanswerable() sshroute.Result {
	return sshroute.Result{ExitCode: 1, Stderr: "no such interface on this substrate"}
}

func TestEveryProbeTheSubstrateCannotAnswerIsNamed(t *testing.T) {
	host := hostAnswering(map[string]sshroute.Result{
		"cat /etc/os-release":         {Stdout: "PLATFORM_ID=\"platform:el9\"\nVERSION_ID=\"9.5\"\n"},
		"uname -r":                    unanswerable(),
		"cat /sys/fs/selinux/enforce": unanswerable(),
		"getent passwd":               unanswerable(),
		"systemctl list-unit-files --type=service --no-legend": unanswerable(),
		"rpm -qa --qf %{NAME}\n":                               unanswerable(),
	})

	state, err := CaptureState(context.Background(), host)
	if err != nil {
		t.Fatalf("capture the state of the host: %v", err)
	}

	want := []string{"kernel", "selinux", "accounts", "units", "packages"}
	if strings.Join(state.Missing, ",") != strings.Join(want, ",") {
		t.Fatalf("the state names %v as unanswered, want every probe the substrate could not answer: %v", state.Missing, want)
	}
}

func TestTheAccountsOfAHostThatAnswersAreNotNamedMissing(t *testing.T) {
	host := hostAnswering(map[string]sshroute.Result{
		"cat /etc/os-release":         {Stdout: "PLATFORM_ID=\"platform:el9\"\n"},
		"uname -r":                    {Stdout: "5.14.0-427.el9.x86_64\n"},
		"cat /sys/fs/selinux/enforce": {Stdout: "1\n"},
		"getent passwd":               {Stdout: "root:x:0:0:root:/root:/bin/bash\n"},
		"systemctl list-unit-files --type=service --no-legend": {Stdout: "sshd.service enabled\n"},
		"rpm -qa --qf %{NAME}\n":                               {Stdout: "bash\n"},
	})

	state, err := CaptureState(context.Background(), host)
	if err != nil {
		t.Fatalf("capture the state of the host: %v", err)
	}

	if len(state.Missing) != 0 {
		t.Fatalf("the state names %v as unanswered, want nothing missing from a host that answers", state.Missing)
	}
	if len(state.Accounts) != 1 {
		t.Fatalf("the accounts of the host = %v, want the host's own records", state.Accounts)
	}
}
