package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func agentConfig(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	caPath := filepath.Join(root, "ca.pem")
	if err := os.WriteFile(caPath, []byte("-----BEGIN CERTIFICATE-----\n"), 0o600); err != nil {
		t.Fatalf("write the trust anchor: %v", err)
	}

	body := strings.Join([]string{
		"manager:",
		"  address: \"127.0.0.1:1\"",
		"ca_path: " + caPath,
		"state_dir: " + filepath.Join(root, "state"),
		"hostname: node-a.example.test",
		"ssh_host_key: /etc/ssh/ssh_host_ed25519_key.pub",
		"role_manifest: /etc/odh-agent/conf/role-manifest.json",
		"role_manifest_schema: /etc/odh-agent/conf/role-manifest.schema.json",
		"",
	}, "\n")

	path := filepath.Join(root, "agent.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write the agent configuration: %v", err)
	}
	return path
}

func tokenFile(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "enrollment-token")
	if err := os.WriteFile(path, []byte(content), 0o400); err != nil {
		t.Fatalf("write the enrollment token: %v", err)
	}
	return path
}

func TestTheEnrollCommandConsumesTheTokenFileItReads(t *testing.T) {
	path := tokenFile(t, "an-issued-token\n")

	if code := run([]string{"enroll", "--config", agentConfig(t), "--token-file", path}); code == 0 {
		t.Fatal("enrolling against an unreachable Manager reported success")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the token file is still on the host: %v", err)
	}
}

func TestTheEnrollCommandRefusesAnEmptyTokenFileWithoutConsumingIt(t *testing.T) {
	path := tokenFile(t, "\n")

	if code := run([]string{"enroll", "--config", agentConfig(t), "--token-file", path}); code != 2 {
		t.Fatalf("exit = %d, want the refusal of an empty token", code)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the token file was consumed before it was read: %v", err)
	}
}

func TestTheEnrollCommandTakesTheTokenFromExactlyOneSource(t *testing.T) {
	path := tokenFile(t, "an-issued-token\n")

	if code := run([]string{"enroll", "--config", agentConfig(t), "--token", "an-issued-token", "--token-file", path}); code != 2 {
		t.Fatalf("exit = %d, want the refusal of two token sources", code)
	}
	if code := run([]string{"enroll", "--config", agentConfig(t)}); code != 2 {
		t.Fatalf("exit = %d, want the refusal of no token source", code)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("a refused invocation consumed the token file: %v", err)
	}
}
