package agentclient_test

import (
	"context"
	"errors"
	"os"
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

func placedDocument(t *testing.T, source, name string, mutate func([]byte) []byte) string {
	t.Helper()

	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read %s: %v", source, err)
	}
	if mutate != nil {
		content = mutate(content)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("place %s: %v", name, err)
	}
	return path
}

func addedNewline(content []byte) []byte {
	return append(append([]byte{}, content...), '\n')
}

func TestAnAgentWithoutAUsableRoleManifestRefusesToStart(t *testing.T) {
	cases := []struct {
		name   string
		loader func(t *testing.T) agentconfig.Config
		reason string
	}{
		{
			name: "an unreadable manifest",
			loader: func(t *testing.T) agentconfig.Config {
				return agentConfigFor(t, filepath.Join(t.TempDir(), "role-manifest.json"), schemaPath)
			},
			reason: agentconfig.ReasonPlacedDocumentUnreadable,
		},
		{
			name: "an unreadable schema",
			loader: func(t *testing.T) agentconfig.Config {
				return agentConfigFor(t, starterSetPath, filepath.Join(t.TempDir(), "role-manifest.schema.json"))
			},
			reason: agentconfig.ReasonPlacedDocumentUnreadable,
		},
		{
			name: "a manifest the Agent does not pin",
			loader: func(t *testing.T) agentconfig.Config {
				return agentConfigFor(t, placedDocument(t, starterSetPath, "role-manifest.json", addedNewline), schemaPath)
			},
			reason: agentconfig.ReasonPlacedDocumentMismatch,
		},
		{
			name: "a schema the Agent does not pin",
			loader: func(t *testing.T) agentconfig.Config {
				return agentConfigFor(t, starterSetPath, placedDocument(t, schemaPath, "role-manifest.schema.json", addedNewline))
			},
			reason: agentconfig.ReasonPlacedDocumentMismatch,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := &strings.Builder{}
			err := agentclient.Run(context.Background(), tc.loader(t), out)

			var refusal agentclient.StartRefusal
			if !errors.As(err, &refusal) {
				t.Fatalf("start error = %v, want a start refusal", err)
			}
			if !strings.HasPrefix(refusal.Reason, tc.reason) {
				t.Fatalf("start refusal = %q, want the named reason %s", refusal.Reason, tc.reason)
			}
		})
	}
}

func TestAnAgentWithTheDeclaredManifestStartsBeyondAdmission(t *testing.T) {
	manifest := placedDocument(t, starterSetPath, "role-manifest.json", nil)
	schema := placedDocument(t, schemaPath, "role-manifest.schema.json", nil)

	out := &strings.Builder{}
	err := agentclient.Run(context.Background(), agentConfigFor(t, manifest, schema), out)

	var refusal agentclient.StartRefusal
	if errors.As(err, &refusal) {
		t.Fatalf("start error = %v, want the declared manifest to be admitted", err)
	}
	if err == nil {
		t.Fatal("the agent started without an enrolled identity")
	}
}
