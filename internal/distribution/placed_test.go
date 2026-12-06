package distribution_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

func documentDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestThePinnedDistributionPinsTheDocumentsItPlacesOnAHost(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}

	roleManifest, err := os.ReadFile(roleManifestPath)
	if err != nil {
		t.Fatalf("read the declared starter set: %v", err)
	}
	roleSchema, err := os.ReadFile(roleSchemaPath)
	if err != nil {
		t.Fatalf("read the published role-manifest schema: %v", err)
	}

	placed := []distribution.PlacedDocument{
		{ID: "role-manifest", Content: roleManifest},
		{ID: "role-manifest-schema", Content: roleSchema},
	}
	if err := manifest.VerifyDocuments(placed); err != nil {
		t.Fatalf("the pinned distribution does not pin the documents it places: %v", err)
	}
	if len(manifest.PlacedDocuments) != len(placed) {
		t.Fatalf("placed documents = %d, want %d", len(manifest.PlacedDocuments), len(placed))
	}
}

func TestAPlacedDocumentIsRefusedWhenItIsNotWhatTheDistributionPinned(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	roleManifest, err := os.ReadFile(roleManifestPath)
	if err != nil {
		t.Fatalf("read the declared starter set: %v", err)
	}
	roleSchema, err := os.ReadFile(roleSchemaPath)
	if err != nil {
		t.Fatalf("read the published role-manifest schema: %v", err)
	}

	cases := []struct {
		name      string
		code      string
		documents []distribution.PlacedDocument
	}{
		{
			name: "a swapped role manifest",
			code: distribution.CodeDigestMismatch,
			documents: []distribution.PlacedDocument{
				{ID: "role-manifest", Content: append(append([]byte{}, roleManifest...), ' ')},
				{ID: "role-manifest-schema", Content: roleSchema},
			},
		},
		{
			name: "a document the distribution does not pin",
			code: distribution.CodeUnknownDocument,
			documents: []distribution.PlacedDocument{
				{ID: "role-manifest", Content: roleManifest},
				{ID: "host-contract", Content: []byte("{}\n")},
			},
		},
		{
			name: "a document with no content",
			code: distribution.CodeMediaDamaged,
			documents: []distribution.PlacedDocument{
				{ID: "role-manifest"},
			},
		},
		{
			name:      "no document at all",
			code:      distribution.CodeMediaDamaged,
			documents: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := manifest.VerifyDocuments(tc.documents)
			requireRefusal(t, err, tc.code)
		})
	}
}

func TestARunningExecutableIsCheckedAgainstThePayloadTheDistributionPinned(t *testing.T) {
	manifest, media := testDistribution(t)
	entries := media.Bundles[0].Entries
	reference, err := manifest.Resolve("one")
	if err != nil {
		t.Fatalf("resolve the pinned bundle: %v", err)
	}

	observed := []distribution.Observed{{Path: reference.PayloadRoot + "/bin/one", Digest: documentDigest(entries[0].Content)}}
	if err := manifest.VerifyRuntime("one", entries, observed); err != nil {
		t.Fatalf("verify the observed runtime: %v", err)
	}
}

func TestARunningExecutableTheReleaseDidNotPinIsRefused(t *testing.T) {
	manifest, media := testDistribution(t)
	entries := media.Bundles[0].Entries
	reference, err := manifest.Resolve("one")
	if err != nil {
		t.Fatalf("resolve the pinned bundle: %v", err)
	}

	cases := []struct {
		name     string
		code     string
		bundle   string
		observed []distribution.Observed
	}{
		{
			name:   "a binary that is not the one the bundle ships",
			code:   distribution.CodeDigestMismatch,
			bundle: "one",
			observed: []distribution.Observed{
				{Path: reference.PayloadRoot + "/bin/one", Digest: documentDigest([]byte("something else\n"))},
			},
		},
		{
			name:   "a binary the bundle does not carry",
			code:   distribution.CodeMediaDamaged,
			bundle: "one",
			observed: []distribution.Observed{
				{Path: reference.PayloadRoot + "/bin/other", Digest: documentDigest(entries[0].Content)},
			},
		},
		{
			name:   "a binary outside the immutable payload",
			code:   distribution.CodePathTraversal,
			bundle: "one",
			observed: []distribution.Observed{
				{Path: "/var/lib/odh/roles/cluster-a-namenode-nn1/bin/one", Digest: documentDigest(entries[0].Content)},
			},
		},
		{
			name:     "nothing observed at all",
			code:     distribution.CodeMediaDamaged,
			bundle:   "one",
			observed: nil,
		},
		{
			name:   "a bundle the distribution does not pin",
			code:   distribution.CodeUnknownArtifact,
			bundle: "three",
			observed: []distribution.Observed{
				{Path: reference.PayloadRoot + "/bin/one", Digest: documentDigest(entries[0].Content)},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := manifest.VerifyRuntime(tc.bundle, entries, tc.observed)
			requireRefusal(t, err, tc.code)
		})
	}
}
