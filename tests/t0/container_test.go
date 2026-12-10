package t0_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

const (
	t0Artifacts        = "/artifacts"
	t0SudoersDirectory = "/etc/sudoers.d"
	t0PrivilegedPrefix = "/usr/bin/sudo -n "
)

type t0Container struct {
	t       *testing.T
	name    string
	account string
	staging string

	mu       sync.Mutex
	executed []string
	targets  []sshroute.Target
	failures []string
}

func buildT0Image(t *testing.T, tag string, dockerfile string, files map[string]string) {
	t.Helper()

	if _, err := exec.LookPath(containerEngine); err != nil {
		t.Fatalf("the T0 self-check needs %s on this machine: %v", containerEngine, err)
	}
	build := t.TempDir()
	if err := os.WriteFile(filepath.Join(build, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
		t.Fatalf("write the container build context: %v", err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(build, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s into the build context: %v", name, err)
		}
	}
	output, err := exec.Command(containerEngine, "build", "--network", buildNetwork, "-t", tag, build).CombinedOutput()
	if err != nil {
		t.Fatalf("the T0 self-check could not build its container image %s: %v\n%s", tag, err, output)
	}
}

func startT0Container(t *testing.T, image string, account string, arguments ...string) *t0Container {
	t.Helper()

	if !effect.Literal(account) {
		t.Fatalf("the principal account %q is not a literal token", account)
	}
	staging := t.TempDir()
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("draw a container name: %v", err)
	}
	name := "odh-t0-" + fmt.Sprintf("%x", suffix)

	run := append([]string{
		"run", "-d", "--name", name, "--network", verifyNetwork,
		"-v", staging + ":" + t0Artifacts,
	}, arguments...)
	run = append(run, image, "sleep", "infinity")
	output, err := exec.Command(containerEngine, run...).CombinedOutput()
	if err != nil {
		t.Fatalf("the T0 self-check could not start its container: %v\n%s", err, output)
	}
	t.Cleanup(func() { _ = exec.Command(containerEngine, "rm", "-f", name).Run() })

	return &t0Container{t: t, name: name, account: account, staging: staging}
}

func (c *t0Container) exec(ctx context.Context, user string, stdin []byte, argv []string) (sshroute.Result, error) {
	arguments := []string{"exec"}
	if stdin != nil {
		arguments = append(arguments, "-i")
	}
	arguments = append(arguments, "-u", user, c.name)
	arguments = append(arguments, argv...)

	command := exec.CommandContext(ctx, containerEngine, arguments...)
	if stdin != nil {
		command.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr

	err := command.Run()
	code := 0
	if err != nil {
		exit := &exec.ExitError{}
		if !errors.As(err, &exit) {
			c.failure(strings.Join(argv, " "))
			return sshroute.Result{}, err
		}
		code = exit.ExitCode()
	}
	c.record(strings.Join(argv, " "))
	return sshroute.Result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}, nil
}

func (c *t0Container) record(command string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.executed = append(c.executed, command)
}

func (c *t0Container) failure(command string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures = append(c.failures, command)
}

func (c *t0Container) addressed(target sshroute.Target) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.targets = append(c.targets, target)
}

func (c *t0Container) Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	return c.exec(ctx, c.account, stdin, argv)
}

func (c *t0Container) run(ctx context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	result, err := c.exec(ctx, c.account, stdin, append([]string{path}, arguments...))
	if err != nil {
		return "", "", err
	}
	if result.ExitCode != 0 {
		return result.Stdout, result.Stderr, agentclient.Exit{Status: int32(result.ExitCode)}
	}
	return result.Stdout, result.Stderr, nil
}

func (c *t0Container) Close() error { return nil }

func (c *t0Container) rolePreparationDialer() roleprep.Dialer {
	return func(_ context.Context, target sshroute.Target) (roleprep.Route, error) {
		c.addressed(target)
		return c, nil
	}
}

func (c *t0Container) deliveryDialer() delivery.Dialer {
	return func(_ context.Context, target sshroute.Target) (delivery.Route, error) {
		c.addressed(target)
		return c, nil
	}
}

func (c *t0Container) root(argv ...string) (string, string, int) {
	c.t.Helper()

	result, err := c.exec(context.Background(), "root", nil, argv)
	if err != nil {
		c.t.Fatalf("run %v as root in the container: %v", argv, err)
	}
	return result.Stdout, result.Stderr, result.ExitCode
}

func (c *t0Container) stage(name string, content []byte) {
	c.t.Helper()

	if err := os.WriteFile(filepath.Join(c.staging, name), content, 0o644); err != nil {
		c.t.Fatalf("stage %s for the container: %v", name, err)
	}
}

func (c *t0Container) installSudoers(account string, content string) {
	c.t.Helper()

	c.stage(account, []byte(content))
	stdout, stderr, code := c.root("install", "-m", "0440", "-o", "root", "-g", "root",
		t0Artifacts+"/"+account, t0SudoersDirectory+"/"+account)
	if code != 0 {
		c.t.Fatalf("install the list of %s into the container: %d (%s%s)", account, code, stdout, stderr)
	}
}

func (c *t0Container) installFile(name string, destination string, content []byte, mode string) {
	c.t.Helper()

	c.stage(name, content)
	directory := destination[:strings.LastIndex(destination, "/")]
	if _, stderr, code := c.root("install", "-d", "-m", "0755", directory); code != 0 {
		c.t.Fatalf("create %s in the container: %d (%s)", directory, code, stderr)
	}
	stdout, stderr, code := c.root("install", "-m", mode, t0Artifacts+"/"+name, destination)
	if code != 0 {
		c.t.Fatalf("place %s in the container: %d (%s%s)", destination, code, stdout, stderr)
	}
}

func (c *t0Container) sudoersOf(account string) string {
	c.t.Helper()

	stdout, stderr, code := c.root("cat", t0SudoersDirectory+"/"+account)
	if code != 0 {
		c.t.Fatalf("read the installed list of %s: %d (%s)", account, code, stderr)
	}
	return stdout
}

func (c *t0Container) present(path string) bool {
	c.t.Helper()

	_, _, code := c.root("stat", "-c", "%U:%G:%a", path)
	return code == 0
}

func (c *t0Container) state(path string) string {
	c.t.Helper()

	stdout, _, code := c.root("stat", "-c", "%U:%G:%a", path)
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(stdout)
}

func (c *t0Container) accountOf(name string) string {
	c.t.Helper()

	stdout, _, code := c.root("getent", "passwd", name)
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(stdout)
}

func (c *t0Container) commands() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string{}, c.executed...)
}

func (c *t0Container) privileged() []string {
	found := make([]string, 0, 16)
	for _, command := range c.commands() {
		if strings.HasPrefix(command, t0PrivilegedPrefix) {
			found = append(found, command)
		}
	}
	return found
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

func (c *t0Container) addressedTargets() []sshroute.Target {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]sshroute.Target{}, c.targets...)
}

func (c *t0Container) assertCarried(t *testing.T) {
	t.Helper()

	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.failures) != 0 {
		t.Fatalf("the container route could not carry %v", c.failures)
	}
}

func t0MediaDirectory(t *testing.T, image string) string {
	t.Helper()

	media, err := os.MkdirTemp("", "odh-t0-media")
	if err != nil {
		t.Fatalf("create the media directory the container mounts: %v", err)
	}
	if err := os.Chmod(media, 0o755); err != nil {
		t.Fatalf("make the media directory traversable for the container accounts: %v", err)
	}
	t.Cleanup(func() {
		_ = exec.Command(containerEngine, "run", "--rm", "-v", media+":/cleanup", image, "sh", "-c", "rm -rf /cleanup/*").Run()
		_ = os.RemoveAll(media)
	})
	return media
}

func writeT0PrincipalKey(t *testing.T) string {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the manager key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "odh-manager")
	if err != nil {
		t.Fatalf("marshal the manager key: %v", err)
	}
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatalf("write the manager key: %v", err)
	}
	return path
}

func t0Emitted(t *testing.T) (privilege.Emitted, rolemanifest.Manifest, privilege.List, privilege.List) {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	pinned, err := distribution.Load(distributionPath, distributionShape)
	if err != nil {
		t.Fatalf("load the distribution manifest: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	managersList, declared := emitted.List(rolemanifest.Manager)
	if !declared {
		t.Fatal("the emitted lists carry no manager's list")
	}
	agentsList, declared := emitted.List(rolemanifest.Agent)
	if !declared {
		t.Fatal("the emitted lists carry no agent's list")
	}
	return emitted, manifest, managersList, agentsList
}

func t0EmittedLists(t *testing.T) privilege.Emitted {
	t.Helper()

	emitted, _, _, _ := t0Emitted(t)
	return emitted
}

func t0PayloadPath(t *testing.T, artifact string) string {
	t.Helper()

	pinned, err := distribution.Load(distributionPath, distributionShape)
	if err != nil {
		t.Fatalf("load the distribution manifest: %v", err)
	}
	reference, err := pinned.Resolve(artifact)
	if err != nil {
		t.Fatalf("resolve the artifact %s: %v", artifact, err)
	}
	return reference.PayloadRoot
}

func t0SudoImage(accounts ...string) string {
	image := "FROM " + preflightBase + "\nRUN dnf install -y -q sudo && dnf clean all"
	for _, account := range accounts {
		image += " && useradd --system --shell /sbin/nologin " + account
	}
	return image + "\n"
}

func t0PrivilegedCommand(argv []string) string {
	return strings.Join(argv, " ")
}

func t0SudoDenied(stderr string) bool {
	lowered := strings.ToLower(stderr)
	for _, phrase := range []string{"a password is required", "is not allowed to execute", "is not in the sudoers file", "may not run sudo"} {
		if strings.Contains(lowered, phrase) {
			return true
		}
	}
	return false
}
