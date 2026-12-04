package agentconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
)

const (
	RoleManifestDigest       = "sha256:56724ca0564462e738d11c194df7272b7926e739c985610c379615b9731247b9"
	RoleManifestSchemaDigest = "sha256:beccbd33cb5bf082e898edbdab3bc4c40432c32b2b59659f12937b4bb6a26c04"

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
