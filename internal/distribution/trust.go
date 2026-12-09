package distribution

import (
	"crypto/ed25519"
	"encoding/hex"
	"sort"
)

const (
	pinnedKeyID     = "odh-release-2026"
	pinnedKeyHex    = "37c1152f64ab78b414a0e0118d9b05f3765232a9d87341496d28efa2d54c338f"
	signatureLength = ed25519.SignatureSize
)

type Key struct {
	ID        string
	PublicKey ed25519.PublicKey
}

type Trust struct {
	keys map[string]ed25519.PublicKey
}

type Signature struct {
	KeyID string
	Bytes []byte
}

func PinnedTrust() Trust {
	public, err := hex.DecodeString(pinnedKeyHex)
	if err != nil || len(public) != ed25519.PublicKeySize {
		return Trust{keys: map[string]ed25519.PublicKey{}}
	}
	return Trust{keys: map[string]ed25519.PublicKey{pinnedKeyID: ed25519.PublicKey(public)}}
}

func NewTrust(keys ...Key) (Trust, error) {
	admitted := make(map[string]ed25519.PublicKey, len(keys))
	for _, key := range keys {
		if key.ID == "" || len(key.PublicKey) != ed25519.PublicKeySize {
			return Trust{}, refuse(CodeTrustMaterial, "a trusted material is not a usable ed25519 public key: %q", key.ID)
		}
		if _, declared := admitted[key.ID]; declared {
			return Trust{}, refuse(CodeTrustMaterial, "a trusted material is declared twice: %s", key.ID)
		}
		admitted[key.ID] = key.PublicKey
	}
	return Trust{keys: admitted}, nil
}

func (t Trust) IsZero() bool {
	return t.keys == nil
}

func (t Trust) KeyIDs() []string {
	identifiers := make([]string, 0, len(t.keys))
	for id := range t.keys {
		identifiers = append(identifiers, id)
	}
	sort.Strings(identifiers)
	return identifiers
}

func VerifySignature(source []byte, signature Signature, trust Trust) error {
	public, pinned := trust.keys[signature.KeyID]
	if !pinned {
		return refuse(CodeUntrustedKey, "the fixed trusted materials do not pin key %q", signature.KeyID)
	}
	if len(signature.Bytes) != signatureLength {
		return refuse(CodeSignatureInvalid, "the signature over key %s is not %d bytes", signature.KeyID, signatureLength)
	}
	if !ed25519.Verify(public, source, signature.Bytes) {
		return refuse(CodeSignatureInvalid, "the signature by key %s does not cover these manifest bytes", signature.KeyID)
	}
	return nil
}

func Verified(source, schemaSource []byte, signature Signature, trust Trust) (Manifest, error) {
	if err := VerifySignature(source, signature, trust); err != nil {
		return Manifest{}, err
	}
	manifest, err := Parse(source, schemaSource)
	if err != nil {
		return Manifest{}, err
	}
	if manifest.PlanOnly {
		return Manifest{}, refuse(CodePlanOnly, "the signed manifest is a plan and pins no built artifact: %s %s", manifest.Distribution.ID, manifest.Distribution.Version)
	}
	return manifest, nil
}
