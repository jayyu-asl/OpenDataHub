package t0_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/acceptance"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

type host interface {
	acceptance.HostTarget
	Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error)
	commands() []string
	privileged() []string
	addressedTargets() []sshroute.Target
	assertCarried(t *testing.T)
	run(ctx context.Context, stdin []byte, path string, arguments ...string) (string, string, error)
	dialer() roleprep.Dialer
}

type recordedHost struct {
	acceptance.HostTarget

	account string

	mu       sync.Mutex
	executed []string
	targets  []sshroute.Target
	failures []string
}

type reporting interface {
	ReportTo(hook func(command string, err error))
}

func record(t *testing.T, account string, target acceptance.HostTarget) *recordedHost {
	t.Helper()

	held := recordedOver(account, target)
	if reported, carries := target.(reporting); carries {
		reported.ReportTo(held.observe)
	} else {
		t.Fatalf("%T cannot report the commands it executes", target)
	}
	return held
}

func recordedOver(account string, target acceptance.HostTarget) *recordedHost {
	return &recordedHost{HostTarget: target, account: account}
}

func (h *recordedHost) observe(command string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.executed = append(h.executed, command)
	if err != nil {
		h.failures = append(h.failures, command)
	}
}

func (h *recordedHost) Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	return h.Exec(ctx, h.account, stdin, argv)
}

func (h *recordedHost) Close() error { return nil }

func (h *recordedHost) run(ctx context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	result, err := h.Exec(ctx, h.account, stdin, append([]string{path}, arguments...))
	if err != nil {
		return "", "", err
	}
	if result.ExitCode != 0 {
		return result.Stdout, result.Stderr, agentclient.Exit{Status: int32(result.ExitCode)}
	}
	return result.Stdout, result.Stderr, nil
}

func (h *recordedHost) addressed(target sshroute.Target) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.targets = append(h.targets, target)
}

func (h *recordedHost) commands() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.executed...)
}

func (h *recordedHost) privileged() []string {
	found := make([]string, 0, 16)
	for _, command := range h.commands() {
		if strings.HasPrefix(command, t0PrivilegedPrefix) {
			found = append(found, command)
		}
	}
	return found
}

func (h *recordedHost) addressedTargets() []sshroute.Target {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]sshroute.Target{}, h.targets...)
}

func (h *recordedHost) assertCarried(t *testing.T) {
	t.Helper()

	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.failures) != 0 {
		t.Fatalf("the route could not carry %v", h.failures)
	}
}

func (h *recordedHost) dialer() roleprep.Dialer {
	return func(_ context.Context, target sshroute.Target) (roleprep.Route, error) {
		h.addressed(target)
		return h, nil
	}
}

func rootOf(t *testing.T, target host, argv ...string) (string, string, int) {
	t.Helper()

	result, err := target.Exec(context.Background(), "root", nil, argv)
	if err != nil {
		t.Fatalf("run %v as root: %v", argv, err)
	}
	return result.Stdout, result.Stderr, result.ExitCode
}

func installSudoers(t *testing.T, target host, account string, content string) {
	t.Helper()

	target.InstallFile(account, t0SudoersDirectory+"/"+account, []byte(content), "0440")
}

func sudoersOf(t *testing.T, target host, account string) string {
	t.Helper()

	stdout, stderr, code := rootOf(t, target, "cat", t0SudoersDirectory+"/"+account)
	if code != 0 {
		t.Fatalf("read the installed list of %s: %d (%s)", account, code, stderr)
	}
	return stdout
}

func present(t *testing.T, target host, path string) bool {
	t.Helper()

	_, _, code := rootOf(t, target, "stat", "-c", "%U:%G:%a", path)
	return code == 0
}

func stateOf(t *testing.T, target host, path string) string {
	t.Helper()

	stdout, _, code := rootOf(t, target, "stat", "-c", "%U:%G:%a", path)
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(stdout)
}

func t0OnlyListingReads(t *testing.T, commands []string) {
	t.Helper()

	if len(commands) == 0 {
		t.Fatal("the run never read the effective privileges")
	}
	for _, command := range commands {
		if command != t0PrivilegedPrefix+"--list" {
			t.Fatalf("the run executed %q, want only reads of the effective privileges", command)
		}
	}
}
