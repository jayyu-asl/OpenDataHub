package agentconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
)

const (
	RoleManifestDigest       = "sha256:916c627c2999374e6b8247563ddd6401766e4ff7816e68e877bc5bfcc35b8d05"
	RoleManifestSchemaDigest = "sha256:ab7e786896b09307e57b0d3df30635394317f27ecdc925a3d5f639fd21f4adb5"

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
