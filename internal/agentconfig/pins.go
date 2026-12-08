package agentconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
)

const (
	RoleManifestDigest       = "sha256:9fdae12b0605c68950ae89ffe20faed4206a3bff3d470f626c4abd97c76b33f9"
	RoleManifestSchemaDigest = "sha256:6e05b154a0d8f113174a6a93dcd0ef6919fc91256be1c67ebbc0e56f4c3bde9d"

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
