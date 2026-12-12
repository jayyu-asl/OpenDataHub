package t0_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/acceptance"
	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

type stubRoute struct {
	carried acceptance.HostTarget
}

func unshaped(argv []string) (string, []string) {
	if len(argv) > 4 && argv[0] == "sudo" && argv[1] == "-n" && argv[2] == "-u" && argv[4] == "--" {
		return argv[3], argv[5:]
	}
	return "", argv
}

func (r stubRoute) Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	user, asked := unshaped(argv)
	return r.carried.Exec(ctx, user, stdin, asked)
}

func (r stubRoute) Close() error { return nil }

type recordingRoute struct {
	carried stubRoute
	held    *recordedHost
}

func (r recordingRoute) Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	_, asked := unshaped(argv)
	result, err := r.carried.Run(ctx, argv, stdin)
	r.held.observe(strings.Join(asked, " "), err)
	return result, err
}

func (r recordingRoute) Close() error { return r.carried.Close() }

func guestOver(account string, target *t0Container, login string) (*recordedHost, *acceptance.Guest) {
	held := recordedOver(account, nil)
	guest := &acceptance.Guest{
		Target: sshroute.Target{DNSName: t0HostName, User: login, Fingerprint: t0Fingerprint},
		Dial: func(context.Context, sshroute.Target) (acceptance.Route, error) {
			return recordingRoute{carried: stubRoute{carried: target}, held: held}, nil
		},
	}
	held.HostTarget = guest
	return held, guest
}

func hostTargetContainer(t *testing.T) (*t0Container, string) {
	t.Helper()

	_, manifest, managersList, _ := t0Emitted(t)
	account := manifest.Accounts[rolemanifest.Manager].Name
	image := containertest.Build(t, "odh-t0-host-target", t0SudoImage(containertest.Base(t), account), nil)
	container := startContainer(t, image, account, verifyNetwork)
	installSudoers(t, record(t, account, container), managersList.Account, managersList.Sudoers)
	return container, account
}

func runHostTargetBody(t *testing.T, target host, account string) {
	t.Helper()

	target.InstallFile("odh-target-facts", "/etc/odh-target/facts", []byte("carried\n"), "0644")
	if held := stateOf(t, target, "/etc/odh-target/facts"); held != "root:root:644" {
		t.Fatalf("the installed file is %q, want it placed by the target with its declared owner and mode", held)
	}
	if _, stderr, code := rootOf(t, target, "useradd", "--system", "--shell", "/sbin/nologin", "odh-target"); code != 0 {
		t.Fatalf("create the account on the target: %d (%s)", code, stderr)
	}
	if held := target.AccountOf("odh-target"); !strings.HasPrefix(held, "odh-target:") {
		t.Fatalf("the account of odh-target = %q, want the host's own account record", held)
	}
	result, err := target.Exec(context.Background(), account, nil, []string{"id", "-un"})
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("run a command as %s: %+v (%v)", account, result, err)
	}
	if held := strings.TrimSpace(result.Stdout); held != account {
		t.Fatalf("the command ran as %q, want %s", held, account)
	}
	ran := target.commands()
	for _, prefix := range []string{"install -m 0644", "useradd --system", "id -un"} {
		found := false
		for _, command := range ran {
			if strings.HasPrefix(command, prefix) {
				found = true
			}
		}
		if !found {
			t.Fatalf("the run executed %v, want a command starting %q", ran, prefix)
		}
	}
	target.assertCarried(t)
}

func TestTheScenarioBodyRunsOnTheContainerTarget(t *testing.T) {
	container, account := hostTargetContainer(t)
	runHostTargetBody(t, record(t, account, container), account)
}

func TestTheSameScenarioBodyRunsOnTheGuestTargetOverAnInjectedRoute(t *testing.T) {
	container, account := hostTargetContainer(t)
	held, guest := guestOver(account, container, account)
	t.Cleanup(func() { _ = guest.Close() })

	runHostTargetBody(t, held, account)
}
