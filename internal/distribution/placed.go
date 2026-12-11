package distribution

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

type Document struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
}

type PlacedDocument struct {
	ID      string
	Content []byte
	Digest  string
}

type Observed struct {
	Path   string
	Digest string
}

func (m Manifest) VerifyDocuments(documents []PlacedDocument) error {
	if len(documents) == 0 {
		return refuse(CodeMediaDamaged, "no placed document was offered for verification")
	}

	pinned := make(map[string]string, len(m.PlacedDocuments)+len(m.Definitions))
	for _, document := range m.PlacedDocuments {
		pinned[document.ID] = document.Digest
	}
	for _, pin := range m.Definitions {
		pinned[pin.ID] = pin.Document
	}

	for _, document := range documents {
		digest, declared := pinned[document.ID]
		if !declared {
			return refuse(CodeUnknownDocument, "the distribution pins no document: %s", document.ID)
		}
		reproduced := document.Digest
		if len(document.Content) > 0 {
			reproduced = fileDigest(document.Content)
		}
		if reproduced == "" {
			return refuse(CodeMediaDamaged, "the placed document %s carries no content and no digest", document.ID)
		}
		if reproduced != digest {
			return refuse(CodeDigestMismatch, "the placed document %s reproduces %s and the distribution pins %s", document.ID, reproduced, digest)
		}
	}
	return nil
}

func (m Manifest) VerifyPlaced(bundleID string, entries []Entry, observed []Observed) error {
	reference, err := m.Resolve(bundleID)
	if err != nil {
		return err
	}
	if err := m.VerifyPayload(bundleID, entries); err != nil {
		return err
	}
	if len(observed) == 0 {
		return refuse(CodeMediaDamaged, "no placed file of %s was read", bundleID)
	}

	shipped := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		shipped[entry.Path] = entry.Content
	}
	prefix := reference.PayloadRoot + "/"
	seen := make(map[string]bool, len(observed))
	for _, item := range observed {
		if !strings.HasPrefix(item.Path, prefix) {
			return refuse(CodePathTraversal, "the placed file %s is outside the immutable payload %s of %s", item.Path, reference.PayloadRoot, bundleID)
		}
		relative := strings.TrimPrefix(item.Path, prefix)
		content, carried := shipped[relative]
		if !carried {
			return refuse(CodeMediaDamaged, "the placed payload carries a file the distribution does not: %s", relative)
		}
		if seen[relative] {
			return refuse(CodeMediaDamaged, "the placed payload names one path twice: %s", relative)
		}
		seen[relative] = true
		reproduced := fileDigest(content)
		if reproduced != item.Digest {
			return refuse(CodeDigestMismatch, "the placed file %s is %s and the payload of %s carries %s", item.Path, item.Digest, bundleID, reproduced)
		}
	}
	for _, entry := range entries {
		if !seen[entry.Path] {
			return refuse(CodeMediaDamaged, "the placed payload of %s carries no %s", bundleID, entry.Path)
		}
	}
	return nil
}

func (m Manifest) VerifyRuntime(bundleID string, entries []Entry, observed []Observed) error {
	reference, err := m.Resolve(bundleID)
	if err != nil {
		return err
	}
	if len(observed) == 0 {
		return refuse(CodeMediaDamaged, "no running executable was observed for %s", bundleID)
	}

	shipped := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		shipped[entry.Path] = entry.Content
	}
	prefix := reference.PayloadRoot + "/"

	for _, item := range observed {
		if !strings.HasPrefix(item.Path, prefix) {
			return refuse(CodePathTraversal, "the running executable %s is outside the immutable payload %s of %s", item.Path, reference.PayloadRoot, bundleID)
		}
		relative := strings.TrimPrefix(item.Path, prefix)
		content, carried := shipped[relative]
		if !carried {
			return refuse(CodeMediaDamaged, "the payload of %s carries no %s", bundleID, relative)
		}
		reproduced := fileDigest(content)
		if reproduced != item.Digest {
			return refuse(CodeDigestMismatch, "the running executable %s is %s and the payload of %s carries %s", item.Path, item.Digest, bundleID, reproduced)
		}
	}
	return nil
}

func (m Manifest) VerifyPayload(bundleID string, entries []Entry) error {
	reference, err := m.Resolve(bundleID)
	if err != nil {
		return err
	}
	identity, err := ContentDigest(entries)
	if err != nil {
		return err
	}
	if identity != reference.Identity {
		return refuse(CodeDigestMismatch, "the payload of %s reproduces %s and the distribution pins %s", bundleID, identity, reference.Identity)
	}
	return nil
}

func fileDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return digestPrefix + hex.EncodeToString(sum[:])
}
