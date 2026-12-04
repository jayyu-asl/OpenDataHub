package agentconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
)

const (
	RoleManifestDigest       = "sha256:9040a8cbae030dc4a85e0260a2b0a41ba97e9aec36ebd840ea9e08a94cb07e03"
	RoleManifestSchemaDigest = "sha256:3f2886db3449182d5595292d44dc9613adb338e47b8f2b9ffecb5c352fa46450"

	ReasonPlacedDocumentUnreadable = "placed_document_unreadable"
	ReasonPlacedDocumentMismatch   = "placed_document_mismatch"

	digestPrefix = "sha256:"
)

func (c Config) VerifyPlacedDocuments() error {
	documents := []struct {
		path   string
		digest string
	}{
		{c.RoleManifest, RoleManifestDigest},
		{c.RoleManifestSchema, RoleManifestSchemaDigest},
	}

	for _, document := range documents {
		content, err := os.ReadFile(document.path)
		if err != nil {
			return fmt.Errorf("%s: cannot read %s", ReasonPlacedDocumentUnreadable, document.path)
		}
		reproduced := documentDigest(content)
		if reproduced != document.digest {
			return fmt.Errorf("%s: %s reproduces %s and the Agent pins %s", ReasonPlacedDocumentMismatch, document.path, reproduced, document.digest)
		}
	}
	return nil
}

func documentDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return digestPrefix + hex.EncodeToString(sum[:])
}
