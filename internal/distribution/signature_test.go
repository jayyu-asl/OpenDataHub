package distribution_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

func pinnedSource(t *testing.T) []byte {
	t.Helper()

	source, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read the pinned distribution: %v", err)
	}
	return source
}

func signedDistribution(t *testing.T, keyID string, source, signed []byte) (string, distribution.Trust) {
	t.Helper()

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("draw a signing key: %v", err)
	}
	trust, err := distribution.NewTrust(distribution.Key{ID: keyID, PublicKey: public})
	if err != nil {
		t.Fatalf("admit a trust material: %v", err)
	}

	manifestFile := filepath.Join(t.TempDir(), "distribution-manifest.json")
	if err := os.WriteFile(manifestFile, source, 0o600); err != nil {
		t.Fatalf("write the manifest: %v", err)
	}
	document, err := json.Marshal(map[string]string{
		"key_id":    keyID,
		"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(private, signed)),
	})
	if err != nil {
		t.Fatalf("encode the signature: %v", err)
	}
	if err := os.WriteFile(distribution.SignaturePath(manifestFile), document, 0o600); err != nil {
		t.Fatalf("write the signature: %v", err)
	}
	return manifestFile, trust
}

func TestAVerifiedLoadReadsTheSiblingSignatureAndParsesTheBytes(t *testing.T) {
	source := nonPlanSource(t)
	manifestFile, trust := signedDistribution(t, "test-release", source, source)

	loaded, err := distribution.LoadVerified(manifestFile, schemaPath, trust)
	if err != nil {
		t.Fatalf("load the signed distribution: %v", err)
	}
	if len(loaded.Manifest.Artifacts) != 2 {
		t.Fatalf("artifacts = %d, want 2", len(loaded.Manifest.Artifacts))
	}
	if !bytes.Equal(loaded.Source, source) {
		t.Fatal("the loaded source is not the bytes the signature covers")
	}
	if len(loaded.SchemaSource) == 0 {
		t.Fatal("the loaded document carries no published schema")
	}
	if loaded.Signature.KeyID != "test-release" {
		t.Fatalf("signature key = %q, want test-release", loaded.Signature.KeyID)
	}
}

func TestAVerifiedLoadRefusesWhenTheSignatureFileIsAbsent(t *testing.T) {
	source := pinnedSource(t)
	manifestFile, trust := signedDistribution(t, "test-release", source, source)
	if err := os.Remove(distribution.SignaturePath(manifestFile)); err != nil {
		t.Fatalf("remove the signature: %v", err)
	}

	_, err := distribution.LoadVerified(manifestFile, schemaPath, trust)
	requireRefusal(t, err, distribution.CodeSignatureMissing)
}

func TestAVerifiedLoadRefusesASignatureFileThatIsNotTheSignedDocument(t *testing.T) {
	source := pinnedSource(t)
	manifestFile, trust := signedDistribution(t, "test-release", source, source)
	if err := os.WriteFile(distribution.SignaturePath(manifestFile), []byte("not json"), 0o600); err != nil {
		t.Fatalf("write the signature file: %v", err)
	}

	_, err := distribution.LoadVerified(manifestFile, schemaPath, trust)
	requireRefusal(t, err, distribution.CodeSignatureInvalid)
}

func TestAVerifiedLoadRefusesAnUntrustedKey(t *testing.T) {
	source := pinnedSource(t)
	manifestFile, _ := signedDistribution(t, "test-release", source, source)
	_, other := signedDistribution(t, "other-release", source, source)

	_, err := distribution.LoadVerified(manifestFile, schemaPath, other)
	requireRefusal(t, err, distribution.CodeUntrustedKey)
}

func TestAVerifiedLoadRefusesASignatureThatDoesNotCoverTheBytes(t *testing.T) {
	manifestFile, trust := signedDistribution(t, "test-release", pinnedSource(t), []byte(`{"schema_version":1}`))

	_, err := distribution.LoadVerified(manifestFile, schemaPath, trust)
	requireRefusal(t, err, distribution.CodeSignatureInvalid)
}

func TestTheSignatureIsCheckedBeforeTheDocumentIsParsed(t *testing.T) {
	unparsable := []byte("not a distribution manifest")
	manifestFile, _ := signedDistribution(t, "test-release", unparsable, unparsable)
	_, other := signedDistribution(t, "other-release", unparsable, unparsable)

	_, err := distribution.LoadVerified(manifestFile, schemaPath, other)
	requireRefusal(t, err, distribution.CodeUntrustedKey)
}

func TestAVerifiedLoadRefusesAPlanManifest(t *testing.T) {
	source := pinnedSource(t)
	manifestFile, trust := signedDistribution(t, "test-release", source, source)

	_, err := distribution.LoadVerified(manifestFile, schemaPath, trust)
	requireRefusal(t, err, distribution.CodePlanOnly)
}

func TestAPlanManifestIsRefusedOnlyAfterItsSignatureVerifies(t *testing.T) {
	source := pinnedSource(t)
	manifestFile, _ := signedDistribution(t, "test-release", source, source)
	_, other := signedDistribution(t, "other-release", source, source)

	_, err := distribution.LoadVerified(manifestFile, schemaPath, other)
	requireRefusal(t, err, distribution.CodeUntrustedKey)

	tamperedFile, trust := signedDistribution(t, "test-release", source, []byte(`{"schema_version":1}`))
	_, err = distribution.LoadVerified(tamperedFile, schemaPath, trust)
	requireRefusal(t, err, distribution.CodeSignatureInvalid)
}
