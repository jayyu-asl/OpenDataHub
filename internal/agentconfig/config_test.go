package agentconfig_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/agentconfig"
)

func configFile(t *testing.T, extra string) string {
	t.Helper()

	root := t.TempDir()
	body := fmt.Sprintf(`manager:
  address: "localhost:9443"
ca_path: %q
state_dir: %q
hostname: "node-a.example.test"
%s`, filepath.Join(root, "root.pem"), filepath.Join(root, "state"), extra)
	path := filepath.Join(root, "agent.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write the agent config: %v", err)
	}
	return path
}

func TestTheBufferBoundDefaultsToTheAdmittedCapacity(t *testing.T) {
	cfg, err := agentconfig.Load(configFile(t, ""))
	if err != nil {
		t.Fatalf("load the agent config: %v", err)
	}
	if cfg.BufferSize() != 1024 {
		t.Fatalf("buffer size = %d, want the default 1024", cfg.BufferSize())
	}
}

func TestTheBufferBoundIsConfigurable(t *testing.T) {
	cfg, err := agentconfig.Load(configFile(t, "buffer_entries: 16\n"))
	if err != nil {
		t.Fatalf("load the agent config: %v", err)
	}
	if cfg.BufferSize() != 16 {
		t.Fatalf("buffer size = %d, want 16", cfg.BufferSize())
	}
}

func TestAnUnusableBufferBoundIsRefused(t *testing.T) {
	for _, value := range []string{"0", "-1"} {
		if _, err := agentconfig.Load(configFile(t, "buffer_entries: "+value+"\n")); err == nil {
			t.Fatalf("buffer_entries %s was accepted", value)
		} else if err.Error() != "agent config: invalid value for buffer_entries" {
			t.Fatalf("buffer_entries %s = %q", value, err.Error())
		}
	}
}
