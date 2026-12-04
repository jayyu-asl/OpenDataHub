package agentconfig_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
role_manifest: %q
role_manifest_schema: %q
%s`, filepath.Join(root, "root.pem"), filepath.Join(root, "state"), filepath.Join(root, "role-manifest.json"), filepath.Join(root, "role-manifest.schema.json"), extra)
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

func TestTheRoleManifestPathsAreRequired(t *testing.T) {
	for _, missing := range []string{"role_manifest", "role_manifest_schema"} {
		path := configFile(t, "")
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read the agent config: %v", err)
		}
		kept := ""
		for _, line := range strings.Split(string(source), "\n") {
			if strings.HasPrefix(line, missing+":") {
				continue
			}
			kept += line + "\n"
		}
		if err := os.WriteFile(path, []byte(kept), 0o600); err != nil {
			t.Fatalf("write the agent config: %v", err)
		}
		if _, err := agentconfig.Load(path); err == nil {
			t.Fatalf("a config without %s was accepted", missing)
		} else if err.Error() != "agent config: missing required field "+missing {
			t.Fatalf("%s = %q", missing, err.Error())
		}
	}
}

func TestARelativeRoleManifestPathIsRefused(t *testing.T) {
	for _, field := range []string{"role_manifest", "role_manifest_schema"} {
		path := configFile(t, "")
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read the agent config: %v", err)
		}
		lines := strings.Split(string(source), "\n")
		for index, line := range lines {
			if strings.HasPrefix(line, field+":") {
				lines[index] = field + ": \"roles/starter-set.json\""
			}
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatalf("write the agent config: %v", err)
		}
		if _, err := agentconfig.Load(path); err == nil {
			t.Fatalf("a relative %s was accepted", field)
		} else if err.Error() != "agent config: invalid value for "+field {
			t.Fatalf("%s = %q", field, err.Error())
		}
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
