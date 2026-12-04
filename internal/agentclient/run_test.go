package agentclient_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentconfig"
)

func agentConfigFor(t *testing.T, manifestPath, schemaPath string) agentconfig.Config {
	t.Helper()

	root := t.TempDir()
	return agentconfig.Config{
		Manager:            agentconfig.Manager{Address: "127.0.0.1:1"},
		CAPath:             filepath.Join(root, "root.pem"),
		StateDir:           filepath.Join(root, "state"),
		RoleManifest:       manifestPath,
		RoleManifestSchema: schemaPath,
	}
}

func TestAnAgentWithoutAUsableRoleManifestRefusesToStart(t *testing.T) {
	refusals := []struct {
		name   string
		loader func(t *testing.T) agentconfig.Config
	}{
		{
			name: "an unreadable manifest",
			loader: func(t *testing.T) agentconfig.Config {
				return agentConfigFor(t, filepath.Join(t.TempDir(), "role-manifest.json"), schemaPath)
			},
		},
		{
			name: "an unreadable schema",
			loader: func(t *testing.T) agentconfig.Config {
				return agentConfigFor(t, starterSetPath, filepath.Join(t.TempDir(), "role-manifest.schema.json"))
			},
		},
	}

	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			out := &strings.Builder{}
			err := agentclient.Run(context.Background(), tc.loader(t), out)

			var refusal agentclient.StartRefusal
			if !errors.As(err, &refusal) {
				t.Fatalf("start error = %v, want a start refusal", err)
			}
			if !strings.Contains(refusal.Reason, "rolemanifest") {
				t.Fatalf("start refusal = %q, want the named manifest reason", refusal.Reason)
			}
		})
	}
}

func TestAnAgentWithTheDeclaredManifestStartsBeyondAdmission(t *testing.T) {
	out := &strings.Builder{}
	err := agentclient.Run(context.Background(), agentConfigFor(t, starterSetPath, schemaPath), out)

	var refusal agentclient.StartRefusal
	if errors.As(err, &refusal) {
		t.Fatalf("start error = %v, want the declared manifest to be admitted", err)
	}
	if err == nil {
		t.Fatal("the agent started without an enrolled identity")
	}
}
