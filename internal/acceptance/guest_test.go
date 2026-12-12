package acceptance

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

type fakeRoute struct {
	mu      sync.Mutex
	calls   [][]string
	stdin   []string
	answers map[string]sshroute.Result
}

func newFakeRoute() *fakeRoute {
	return &fakeRoute{answers: map[string]sshroute.Result{}}
}

func (f *fakeRoute) Run(_ context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, argv)
	if stdin != nil {
		f.stdin = append(f.stdin, string(stdin))
	} else {
		f.stdin = append(f.stdin, "")
	}
	return f.answers[strings.Join(argv, " ")], nil
}

func (f *fakeRoute) Close() error { return nil }

func (f *fakeRoute) ran() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	got := make([]string, 0, len(f.calls))
	for _, call := range f.calls {
		got = append(got, strings.Join(call, " "))
	}
	return got
}

func guestOf(route Route) *Guest {
	return &Guest{
		Target: sshroute.Target{DNSName: "guest.example.test", User: "acceptance"},
		Dial: func(context.Context, sshroute.Target) (Route, error) {
			return route, nil
		},
	}
}

func TestTheGuestTargetRunsTheCommandOfTheLoginAccountWithoutSwitchingUser(t *testing.T) {
	route := newFakeRoute()
	guest := guestOf(route)

	if _, err := guest.Exec(context.Background(), "acceptance", nil, []string{"id", "-un"}); err != nil {
		t.Fatalf("run the command of the login account: %v", err)
	}
	if _, err := guest.Exec(context.Background(), "", nil, []string{"id", "-un"}); err != nil {
		t.Fatalf("run the command of the addressed account: %v", err)
	}

	want := []string{"id -un", "id -un"}
	if got := route.ran(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the guest ran %v, want %v", got, want)
	}
}

func TestTheGuestTargetBecomesAnotherUserOverSudo(t *testing.T) {
	route := newFakeRoute()
	guest := guestOf(route)

	if _, err := guest.Exec(context.Background(), "root", nil, []string{"install", "-m", "0440", "/staged", "/etc/sudoers.d/odh-manager"}); err != nil {
		t.Fatalf("run the command as root: %v", err)
	}

	want := "sudo -n -u root -- install -m 0440 /staged /etc/sudoers.d/odh-manager"
	if got := route.ran(); len(got) != 1 || got[0] != want {
		t.Fatalf("the guest ran %v, want %q", got, want)
	}
}

func TestTheGuestTargetInstallsAFileThroughTheVerifiedRoute(t *testing.T) {
	route := newFakeRoute()
	guest := guestOf(route)

	guest.InstallFile("odh-manager", "/etc/sudoers.d/odh-manager", []byte("a list\n"), "0440")

	if err := guest.Err(); err != nil {
		t.Fatalf("install the file: %v", err)
	}
	want := []string{
		"sudo -n -u root -- install -d -m 0755 /etc/sudoers.d",
		"sudo -n -u root -- install -d -m 0755 " + GuestStaging,
		"sudo -n -u root -- tee " + GuestStaging + "/odh-manager",
		"sudo -n -u root -- install -m 0440 " + GuestStaging + "/odh-manager /etc/sudoers.d/odh-manager",
	}
	if got := route.ran(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the guest ran %v, want %v", got, want)
	}
	if route.stdin[2] != "a list\n" {
		t.Fatalf("the staged content travelled as %q, want the installed file's body", route.stdin[2])
	}
}

func TestTheGuestTargetAccountsForAUserOnlyWhenTheHostCarriesIt(t *testing.T) {
	route := newFakeRoute()
	route.answers["getent passwd odh-manager"] = sshroute.Result{Stdout: "odh-manager:x:990:985:ODH Manager:/var/lib/odh-manager:/sbin/nologin\n"}
	guest := guestOf(route)

	if got := guest.AccountOf("odh-manager"); !strings.HasPrefix(got, "odh-manager:x:990:") {
		t.Fatalf("the account of odh-manager = %q", got)
	}
	if got := guest.AccountOf("odh-absent"); got != "" {
		t.Fatalf("the account of odh-absent = %q, want it absent", got)
	}
}

func TestTheGuestTargetRefusesADestinationWithNoDirectory(t *testing.T) {
	route := newFakeRoute()
	guest := guestOf(route)

	guest.InstallFile("odh-manager", "odh-manager", []byte("a list\n"), "0440")

	if err := guest.Err(); err == nil || !strings.Contains(err.Error(), "names no directory") {
		t.Fatalf("the destination with no directory = %v, want a refusal", err)
	}
	if carried := route.ran(); len(carried) != 0 {
		t.Fatalf("the refused install ran %v, want nothing", carried)
	}
}

func TestTheGuestTargetKeepsAFailedInstallAsItsFailure(t *testing.T) {
	route := newFakeRoute()
	route.answers["sudo -n -u root -- install -d -m 0755 "+GuestStaging] = sshroute.Result{ExitCode: 1, Stderr: "read-only file system"}
	guest := guestOf(route)

	guest.InstallFile("odh-manager", "/etc/sudoers.d/odh-manager", []byte("a list\n"), "0440")

	if err := guest.Err(); err == nil || !strings.Contains(err.Error(), "read-only file system") {
		t.Fatalf("the failure of the install = %v, want it kept", err)
	}
	if _, err := guest.Exec(context.Background(), "", nil, []string{"true"}); !errors.Is(err, guest.Err()) {
		t.Fatalf("the next command = %v, want the kept failure", err)
	}
}
