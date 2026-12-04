package distribution

import (
	"encoding/base64"
	"encoding/json"
	"os"
)

const (
	CodeSignatureMissing = "signature_missing"
	signatureFileSuffix  = ".sig"
)

type signatureDocument struct {
	KeyID     string `json:"key_id"`
	Signature string `json:"signature"`
}

type SignedManifest struct {
	Manifest     Manifest
	Source       []byte
	SchemaSource []byte
	Signature    Signature
}

func SignaturePath(manifestPath string) string {
	return manifestPath + signatureFileSuffix
}

func LoadVerified(manifestPath, schemaPath string, trust Trust) (SignedManifest, error) {
	manifestSource, err := os.ReadFile(manifestPath)
	if err != nil {
		return SignedManifest{}, refuse(CodeUnreadable, "manifest unreadable: %s", manifestPath)
	}
	schemaSource, err := os.ReadFile(schemaPath)
	if err != nil {
		return SignedManifest{}, refuse(CodeUnreadable, "published schema unreadable: %s", schemaPath)
	}
	signature, err := loadSignature(SignaturePath(manifestPath))
	if err != nil {
		return SignedManifest{}, err
	}
	manifest, err := Verified(manifestSource, schemaSource, signature, trust)
	if err != nil {
		return SignedManifest{}, err
	}
	return SignedManifest{Manifest: manifest, Source: manifestSource, SchemaSource: schemaSource, Signature: signature}, nil
}

func loadSignature(signaturePath string) (Signature, error) {
	source, err := os.ReadFile(signaturePath)
	if err != nil {
		return Signature{}, refuse(CodeSignatureMissing, "signature file unreadable: %s: %v", signaturePath, err)
	}
	var document signatureDocument
	if err := json.Unmarshal(source, &document); err != nil {
		return Signature{}, refuse(CodeSignatureInvalid, "signature file is not the signed document: %s", signaturePath)
	}
	signature, err := base64.StdEncoding.DecodeString(document.Signature)
	if err != nil {
		return Signature{}, refuse(CodeSignatureInvalid, "signature by key %q is not base64: %v", document.KeyID, err)
	}
	return Signature{KeyID: document.KeyID, Bytes: signature}, nil
}
