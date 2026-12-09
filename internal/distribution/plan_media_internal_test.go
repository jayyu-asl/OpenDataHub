package distribution

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"testing"
)

func TestTheMediaVerificationRefusesAPlanManifestAndChecksTheSignatureFirst(t *testing.T) {
	source, err := os.ReadFile("../../contracts/distribution/distribution-manifest.json")
	if err != nil {
		t.Fatalf("read the pinned distribution: %v", err)
	}
	schema, err := os.ReadFile("../../contracts/distribution/distribution-manifest.schema.json")
	if err != nil {
		t.Fatalf("read the published schema: %v", err)
	}

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("draw a signing key: %v", err)
	}
	trust, err := NewTrust(Key{ID: "test-release", PublicKey: public})
	if err != nil {
		t.Fatalf("admit a trust material: %v", err)
	}
	verification := Verification{
		Distribution: "odh",
		Source:       source,
		SchemaSource: schema,
		Signature:    Signature{KeyID: "test-release", Bytes: ed25519.Sign(private, source)},
		Trust:        trust,
	}

	_, err = verifiedManifest(verification)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodePlanOnly {
		t.Fatalf("the media verification = %v, want the plan refusal", err)
	}

	verification.Trust = PinnedTrust()
	_, err = verifiedManifest(verification)
	if !errors.As(err, &refusal) || refusal.Code != CodeUntrustedKey {
		t.Fatalf("the media verification of an untrusted signature = %v, want the untrusted key before the plan state", err)
	}
}
