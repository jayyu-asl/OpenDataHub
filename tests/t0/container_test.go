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

	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

const (
	t0Artifacts        = "/artifacts"
	t0SudoersDirectory = "/etc/sudoers.d"
	t0PrivilegedPrefix = "/usr/bin/sudo -n "
)

type t0Container struct {
	name    string
	account string
	staging string

	mu      sync.Mutex
	observe func(command string, err error)
}

func startT0Container(t *testing.T, image string, account string, arguments ...string) host {
	t.Helper()

	return record(t, account, startContainer(t, image, account, verifyNetwork, arguments...))
}

func startT0ContainerOn(t *testing.T, image string, account, network string, arguments ...string) host {
	t.Helper()

	return record(t, account, startContainer(t, image, account, network, arguments...))
}

func startContainer(t *testing.T, image string, account, network string, arguments ...string) *t0Container {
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
		"run", "-d", "--name", name, "--network", network,
		"--label", containertest.RunLabel(),
		"-v", staging + ":" + t0Artifacts,
	}, arguments...)
	run = append(run, image, "sleep", "infinity")
	output, err := exec.Command(containerEngine, run...).CombinedOutput()
	if err != nil {
		t.Fatalf("the T0 self-check could not start its container: %v\n%s", err, output)
	}
	t.Cleanup(func() { _ = exec.Command(containerEngine, "rm", "-f", name).Run() })

	return &t0Container{name: name, account: account, staging: staging}
}

func (c *t0Container) Exec(ctx context.Context, user string, stdin []byte, argv []string) (sshroute.Result, error) {
	if user == "" {
		user = c.account
	}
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
			c.report(strings.Join(argv, " "), err)
			return sshroute.Result{}, err
		}
		code = exit.ExitCode()
	}
	c.report(strings.Join(argv, " "), nil)
	return sshroute.Result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}, nil
}

func (c *t0Container) report(command string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.observe != nil {
		c.observe(command, err)
	}
}

func (c *t0Container) ReportTo(hook func(command string, err error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observe = hook
}

func (c *t0Container) Stage(name string, content []byte) {
	if err := os.WriteFile(filepath.Join(c.staging, name), content, 0o644); err != nil {
		panic("t0: cannot stage " + name + ": " + err.Error())
	}
}

func (c *t0Container) InstallFile(name string, destination string, content []byte, mode string) {
	c.Stage(name, content)
	directory := destination[:strings.LastIndex(destination, "/")]
	if result, err := c.Exec(context.Background(), "root", nil, []string{"install", "-d", "-m", "0755", directory}); err != nil || result.ExitCode != 0 {
		panic("t0: cannot create " + directory + ": " + result.Stderr + errText(err))
	}
	if result, err := c.Exec(context.Background(), "root", nil, []string{"install", "-m", mode, t0Artifacts + "/" + name, destination}); err != nil || result.ExitCode != 0 {
		panic("t0: cannot place " + destination + ": " + result.Stderr + errText(err))
	}
}

func (c *t0Container) AccountOf(name string) string {
	result, err := c.Exec(context.Background(), "root", nil, []string{"getent", "passwd", name})
	if err != nil || result.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(result.Stdout)
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (c *t0Container) Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	return c.Exec(ctx, c.account, stdin, argv)
}

func (c *t0Container) Close() error { return nil }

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
		_ = exec.Command(containerEngine, "run", "--rm", "--label", containertest.RunLabel(), "-v", media+":/cleanup", image, "sh", "-c", "rm -rf /cleanup/*").Run()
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

func t0SudoImage(base string, accounts ...string) string {
	image := "FROM " + base + "\n"
	if len(accounts) == 0 {
		return image
	}
	return image + "RUN useradd --system --shell /sbin/nologin " + strings.Join(accounts, " && useradd --system --shell /sbin/nologin ") + "\n"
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
