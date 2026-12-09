package agentconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
)

const (
	RoleManifestDigest       = "sha256:58fd13b55ed2bbfc4621c875711e443f30c5cf98d1ef9c45afaadb73baec2e51"
	RoleManifestSchemaDigest = "sha256:39304cf9892936d71bd1dbc4c0b10d142e2c1b85076d3dbc028417581eb71bd7"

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
