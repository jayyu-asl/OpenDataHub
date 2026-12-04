package agentconfig_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/agentconfig"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

const (
	roleManifestPath           = "../../contracts/roles/starter-set.json"
	roleSchemaPath             = "../../contracts/roles/role-manifest.schema.json"
	distributionManifestPath   = "../../contracts/distribution/distribution-manifest.json"
	distributionSchemaPath     = "../../contracts/distribution/distribution-manifest.schema.json"
	documentRoleManifest       = "role-manifest"
	documentRoleManifestSchema = "role-manifest-schema"
)

func digestOfFile(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func placedDocument(t *testing.T, content []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "role-manifest.json")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write the placed document: %v", err)
	}
	return path
}

func TestTheAgentPinsTheDeclaredRoleDocuments(t *testing.T) {
	if reproduced := digestOfFile(t, roleManifestPath); reproduced != agentconfig.RoleManifestDigest {
		t.Fatalf("the declared starter set reproduces %s and the Agent pins %s", reproduced, agentconfig.RoleManifestDigest)
	}
	if reproduced := digestOfFile(t, roleSchemaPath); reproduced != agentconfig.RoleManifestSchemaDigest {
		t.Fatalf("the published schema reproduces %s and the Agent pins %s", reproduced, agentconfig.RoleManifestSchemaDigest)
	}
}

func TestTheDistributionPinsTheDocumentsTheAgentPins(t *testing.T) {
	manifest, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}

	pinned := map[string]string{
		documentRoleManifest:       agentconfig.RoleManifestDigest,
		documentRoleManifestSchema: agentconfig.RoleManifestSchemaDigest,
	}
	if len(manifest.PlacedDocuments) != len(pinned) {
		t.Fatalf("the distribution pins %d placed documents, want the %d the Agent pins", len(manifest.PlacedDocuments), len(pinned))
	}
	for _, document := range manifest.PlacedDocuments {
		digest, shared := pinned[document.ID]
		if !shared {
			t.Fatalf("the distribution pins %s and the Agent pins no such document", document.ID)
		}
		if document.Digest != digest {
			t.Fatalf("the distribution pins %s at %s and the Agent pins %s", document.ID, document.Digest, digest)
		}
	}
}

func TestAPlacedRoleManifestThatDoesNotReproduceItsPinIsRefused(t *testing.T) {
	cfg := agentconfig.Config{
		RoleManifest:       placedDocument(t, []byte("{}\n")),
		RoleManifestSchema: roleSchemaPath,
	}

	err := cfg.VerifyPlacedDocuments()
	if err == nil {
		t.Fatal("a placed role manifest that does not reproduce its pin was admitted")
	}
	if !strings.HasPrefix(err.Error(), agentconfig.ReasonPlacedDocumentMismatch) {
		t.Fatalf("refusal = %q, want the named digest mismatch", err.Error())
	}
}

func TestAPlacedSchemaThatCannotBeReadIsRefused(t *testing.T) {
	cfg := agentconfig.Config{
		RoleManifest:       roleManifestPath,
		RoleManifestSchema: filepath.Join(t.TempDir(), "role-manifest.schema.json"),
	}

	err := cfg.VerifyPlacedDocuments()
	if err == nil {
		t.Fatal("a placed schema that cannot be read was admitted")
	}
	if !strings.HasPrefix(err.Error(), agentconfig.ReasonPlacedDocumentUnreadable) {
		t.Fatalf("refusal = %q, want the named unreadable document", err.Error())
	}
}
