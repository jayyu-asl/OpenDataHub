package preflight_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/preflight"
)

type manifest map[string]any

func hostDirs(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	for _, name := range []string{"data", "config", "log", "state"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
	}
	return root
}

func manifestFor(root string) manifest {
	dir := func(name string) map[string]any {
		return map[string]any{
			"path":  filepath.Join(root, name),
			"owner": "odh-agent",
			"mode":  "0750",
		}
	}
	return manifest{
		"schema_version": 1,
		"os_id":          "rocky",
		"os_version":     "9.4",
		"principals": map[string]any{
			"install": map[string]any{"name": "odh-install", "uid": 900},
			"agent":   map[string]any{"name": "odh-agent", "uid": 901},
		},
		"paths": map[string]any{
			"data":   dir("data"),
			"config": dir("config"),
			"log":    dir("log"),
			"state":  dir("state"),
		},
	}
}

func writeManifest(t *testing.T, m any) string {
	t.Helper()

	body, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	path := filepath.Join(t.TempDir(), "host-contract.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	return path
}

func check(t *testing.T, path, stateDir string) error {
	t.Helper()

	_, err := preflight.Check(preflight.Contract{ManifestPath: path, StateDir: stateDir})
	return err
}

func TestCheckAcceptsAPreparedHost(t *testing.T) {
	root := hostDirs(t)

	got, err := preflight.Check(preflight.Contract{
		ManifestPath: writeManifest(t, manifestFor(root)),
		StateDir:     filepath.Join(root, "state"),
	})
	if err != nil {
		t.Fatalf("check: %v", err)
	}

	if got.OSID != "rocky" || got.OSVersion != "9.4" {
		t.Errorf("operating system = %s %s", got.OSID, got.OSVersion)
	}
	if got.Paths["data"].Owner != "odh-agent" {
		t.Errorf("data owner = %q", got.Paths["data"].Owner)
	}
	if got.Paths["log"].Path != filepath.Join(root, "log") {
		t.Errorf("log path = %q", got.Paths["log"].Path)
	}
}

func TestCheckAcceptsAnEL8Host(t *testing.T) {
	root := hostDirs(t)
	m := manifestFor(root)
	m["os_id"] = "rhel"
	m["os_version"] = "8.10"

	if err := check(t, writeManifest(t, m), filepath.Join(root, "state")); err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestCheckRefusesWithANamedReason(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(t *testing.T, root string, m manifest) string
		stateDir func(root string) string
		want     string
	}{
		{
			name: "missing manifest",
			mutate: func(t *testing.T, root string, m manifest) string {
				return filepath.Join(t.TempDir(), "absent.json")
			},
			want: "preflight: host contract manifest not found: ",
		},
		{
			name: "unreadable manifest",
			mutate: func(t *testing.T, root string, m manifest) string {
				directory := filepath.Join(t.TempDir(), "host-contract.json")
				if err := os.Mkdir(directory, 0o755); err != nil {
					t.Fatalf("mkdir manifest path: %v", err)
				}
				return directory
			},
			want: "preflight: host contract manifest unreadable: ",
		},
		{
			name: "invalid manifest",
			mutate: func(t *testing.T, root string, m manifest) string {
				path := filepath.Join(t.TempDir(), "host-contract.json")
				if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
					t.Fatalf("write manifest: %v", err)
				}
				return path
			},
			want: "preflight: host contract manifest invalid: ",
		},
		{
			name: "unknown schema version",
			mutate: func(t *testing.T, root string, m manifest) string {
				m["schema_version"] = 2
				return writeManifest(t, m)
			},
			want: "preflight: host contract schema version unsupported: 2",
		},
		{
			name: "missing operating system",
			mutate: func(t *testing.T, root string, m manifest) string {
				delete(m, "os_id")
				return writeManifest(t, m)
			},
			want: "preflight: host contract missing field os_id",
		},
		{
			name: "missing agent principal",
			mutate: func(t *testing.T, root string, m manifest) string {
				delete(m["principals"].(map[string]any), "agent")
				return writeManifest(t, m)
			},
			want: "preflight: host contract missing field principals.agent",
		},
		{
			name: "missing log directory entry",
			mutate: func(t *testing.T, root string, m manifest) string {
				delete(m["paths"].(map[string]any), "log")
				return writeManifest(t, m)
			},
			want: "preflight: host contract missing field paths.log",
		},
		{
			name: "directory entry without an owner",
			mutate: func(t *testing.T, root string, m manifest) string {
				entry := m["paths"].(map[string]any)["data"].(map[string]any)
				delete(entry, "owner")
				return writeManifest(t, m)
			},
			want: "preflight: host contract missing field paths.data.owner",
		},
		{
			name: "foreign operating system",
			mutate: func(t *testing.T, root string, m manifest) string {
				m["os_id"] = "debian"
				m["os_version"] = "12"
				return writeManifest(t, m)
			},
			want: "preflight: unsupported os family: debian 12",
		},
		{
			name: "unsupported enterprise linux major",
			mutate: func(t *testing.T, root string, m manifest) string {
				m["os_id"] = "rhel"
				m["os_version"] = "7.9"
				return writeManifest(t, m)
			},
			want: "preflight: unsupported os family: rhel 7.9",
		},
		{
			name: "required directory missing",
			mutate: func(t *testing.T, root string, m manifest) string {
				entry := m["paths"].(map[string]any)["log"].(map[string]any)
				entry["path"] = filepath.Join(root, "absent")
				return writeManifest(t, m)
			},
			want: "preflight: required directory missing: ",
		},
		{
			name: "required path is a file",
			mutate: func(t *testing.T, root string, m manifest) string {
				path := filepath.Join(root, "log-file")
				if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				entry := m["paths"].(map[string]any)["log"].(map[string]any)
				entry["path"] = path
				return writeManifest(t, m)
			},
			want: "preflight: required path is not a directory: ",
		},
		{
			name: "required directory not writable",
			mutate: func(t *testing.T, root string, m manifest) string {
				path := filepath.Join(root, "sealed")
				if err := os.Mkdir(path, 0o555); err != nil {
					t.Fatalf("mkdir sealed: %v", err)
				}
				if err := os.Chmod(path, 0o555); err != nil {
					t.Fatalf("chmod sealed: %v", err)
				}
				entry := m["paths"].(map[string]any)["data"].(map[string]any)
				entry["path"] = path
				return writeManifest(t, m)
			},
			want: "preflight: required directory not writable: ",
		},
		{
			name: "state directory absent",
			mutate: func(t *testing.T, root string, m manifest) string {
				return writeManifest(t, m)
			},
			stateDir: func(root string) string { return filepath.Join(root, "absent-state") },
			want:     "preflight: state dir missing: ",
		},
		{
			name: "state directory not writable",
			mutate: func(t *testing.T, root string, m manifest) string {
				path := filepath.Join(root, "state-sealed")
				if err := os.Mkdir(path, 0o555); err != nil {
					t.Fatalf("mkdir state-sealed: %v", err)
				}
				if err := os.Chmod(path, 0o555); err != nil {
					t.Fatalf("chmod state-sealed: %v", err)
				}
				return writeManifest(t, m)
			},
			stateDir: func(root string) string { return filepath.Join(root, "state-sealed") },
			want:     "preflight: state dir not writable: ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := hostDirs(t)
			path := tc.mutate(t, root, manifestFor(root))
			stateDir := filepath.Join(root, "state")
			if tc.stateDir != nil {
				stateDir = tc.stateDir(root)
			}

			err := check(t, path, stateDir)
			if err == nil {
				t.Fatal("check accepted an unprepared host")
			}
			if !strings.HasPrefix(err.Error(), "preflight: ") {
				t.Fatalf("reason = %q, want the preflight: prefix", err.Error())
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}
