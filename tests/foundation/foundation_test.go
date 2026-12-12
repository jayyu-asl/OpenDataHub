package foundation_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/coveragetest"
)

func repositoryRoot(t *testing.T) string {
	t.Helper()

	directory, err := os.Getwd()
	if err != nil {
		t.Fatalf("working directory: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			t.Fatal("no go.mod above the test directory")
		}
		directory = parent
	}
}

func build(t *testing.T, name string, ldflags string) string {
	t.Helper()

	root := repositoryRoot(t)
	binary := filepath.Join(t.TempDir(), name)
	args := append([]string{"build"}, coveragetest.BuildFlags()...)
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}
	args = append(args, "-o", binary, "./cmd/"+name)

	command := exec.Command("go", args...)
	command.Dir = root
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, stderr.String())
	}
	return binary
}

func run(t *testing.T, binary string, args ...string) (int, string, string) {
	t.Helper()

	command := exec.Command(binary, args...)
	command.Env = coveragetest.Environment(t, os.Environ())
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	command.Stdout = stdout
	command.Stderr = stderr

	err := command.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("run %s: %v", binary, err)
	}
	return code, stdout.String(), stderr.String()
}

func TestAVersionRunLeavesACoverageCounter(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "profiles")
	t.Setenv(coveragetest.DirectoryVariable, directory)

	binary := build(t, "odh", "")
	code, _, stderr := run(t, binary, "--version")
	if code != 0 {
		t.Fatalf("exit = %d, stderr %s", code, stderr)
	}

	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read the coverage directory: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "covcounters.") {
			return
		}
	}
	t.Fatalf("the child wrote no coverage counter to %s: %v", directory, entries)
}

func TestEveryExecutableReportsItsVersion(t *testing.T) {
	const ldflags = "-X github.com/jayyu-asl/OpenDataHub/internal/version.Version=9.9.9 " +
		"-X github.com/jayyu-asl/OpenDataHub/internal/version.Commit=abc1234 " +
		"-X github.com/jayyu-asl/OpenDataHub/internal/version.Date=2026-01-02T03:04:05Z"

	for _, name := range []string{"controller", "agent", "odh"} {
		t.Run(name, func(t *testing.T) {
			binary := build(t, name, ldflags)

			code, stdout, stderr := run(t, binary, "--version")
			if code != 0 {
				t.Fatalf("exit = %d, stderr %s", code, stderr)
			}
			if lines := strings.Split(strings.TrimSpace(stdout), "\n"); len(lines) != 1 {
				t.Fatalf("version output = %q, want one line", stdout)
			}
			if !strings.Contains(stdout, "9.9.9") {
				t.Fatalf("version output = %q, want the injected version", stdout)
			}
			if !strings.Contains(stdout, "abc1234") {
				t.Fatalf("version output = %q, want the injected commit", stdout)
			}
		})
	}
}

func TestControllerRefusesWithANamedReasonOnStandardError(t *testing.T) {
	binary := build(t, "controller", "")

	root := t.TempDir()
	configPath := filepath.Join(root, "odh.yaml")
	body := "listen: \"127.0.0.1:18443\"\nstate_dir: \"" + root + "\"\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\nkeystore:\n  path: \"" + filepath.Join(root, "controller.age") + "\"\ncontroller:\n  dns_name: \"controller.example.test\"\nagent:\n  listen: \"127.0.0.1:19443\"\ntls:\n  cert: /etc/odh/tls.crt\n"
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	code, stdout, stderr := run(t, binary, "--config", configPath)
	if code != 2 {
		t.Fatalf("exit = %d, want 2 (stdout %s, stderr %s)", code, stdout, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want nothing", stdout)
	}
	if !strings.HasPrefix(stderr, "controller: refusing to start: ") {
		t.Fatalf("stderr = %q, want the refusal prefix", stderr)
	}
	if !strings.Contains(stderr, "config: unknown key tls") {
		t.Fatalf("stderr = %q, want the named reason", stderr)
	}
}

func TestAgentRefusesToRunBeforeEnrollmentExists(t *testing.T) {
	binary := build(t, "agent", "")

	root := t.TempDir()
	configPath := filepath.Join(root, "agent.yaml")
	body := "manager:\n  address: \"127.0.0.1:9443\"\nca_path: \"" + filepath.Join(root, "root.pem") + "\"\nstate_dir: \"" + root + "\"\nrole_manifest: \"" + filepath.Join(repositoryRoot(t), "contracts", "roles", "starter-set.json") + "\"\nrole_manifest_schema: \"" + filepath.Join(repositoryRoot(t), "contracts", "roles", "role-manifest.schema.json") + "\"\n"
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	code, _, stderr := run(t, binary, "run", "--config", configPath)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stderr %s)", code, stderr)
	}
	if !strings.Contains(stderr, "no enrolled identity") {
		t.Fatalf("stderr = %q, want the named refusal", stderr)
	}

	code, _, stderr = run(t, binary, "run")
	if code != 2 {
		t.Fatalf("exit without a config = %d, want 2 (stderr %s)", code, stderr)
	}
}

func TestCliDrivesTheManagerFromTheCheckedInDocument(t *testing.T) {
	binary := build(t, "odh", "")

	server := httptest.NewServer(app.Registry(app.Dependencies{}).Handler(nil))
	defer server.Close()

	code, stdout, stderr := run(t, binary, "getVersion", "--server", server.URL, "--json")
	if code != 0 {
		t.Fatalf("exit = %d, stderr %s", code, stderr)
	}

	var body map[string]string
	if err := json.Unmarshal([]byte(stdout), &body); err != nil {
		t.Fatalf("output %q is not JSON: %v", stdout, err)
	}
	if body["version"] == "" {
		t.Fatalf("body = %v", body)
	}
}
