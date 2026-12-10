package distribution_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	manifestPath       = "../../contracts/distribution/distribution-manifest.json"
	schemaPath         = "../../contracts/distribution/distribution-manifest.schema.json"
	roleManifestPath   = "../../contracts/roles/starter-set.json"
	roleSchemaPath     = "../../contracts/roles/role-manifest.schema.json"
	repositoryRootPath = "../.."
)

func schemaSource(t *testing.T) []byte {
	t.Helper()

	source, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read the published schema: %v", err)
	}
	return source
}

func requireRefusal(t *testing.T, err error, code string) {
	t.Helper()

	if err == nil {
		t.Fatalf("the distribution accepted what must be refused by %s", code)
	}
	var refusal *distribution.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("refusal is not a distribution.Refusal: %v", err)
	}
	if refusal.Code != code {
		t.Fatalf("refusal code = %q, want %q: %v", refusal.Code, code, err)
	}
}

func TestThePinnedDistributionLoads(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}

	if manifest.Distribution.ID != "odh" || manifest.Distribution.Version != "0.1.0" {
		t.Fatalf("distribution = %s %s, want odh 0.1.0", manifest.Distribution.ID, manifest.Distribution.Version)
	}
	if manifest.MediaRevision != "0.1.0-r1" {
		t.Fatalf("media revision = %q, want 0.1.0-r1", manifest.MediaRevision)
	}
	if !manifest.PlanOnly {
		t.Fatal("the checked-in manifest is not marked as a plan")
	}
	if manifest.PayloadRoot != "/opt/odh/bundles" {
		t.Fatalf("payload root = %q, want /opt/odh/bundles", manifest.PayloadRoot)
	}
	if len(manifest.Artifacts) != 14 {
		t.Fatalf("artifacts = %d, want 14", len(manifest.Artifacts))
	}
	for _, artifact := range manifest.Artifacts {
		if artifact.Kind != distribution.KindComponentBundle && artifact.Kind != distribution.KindRuntime {
			continue
		}
		if artifact.PlannedVersion != artifact.Version {
			t.Fatalf("%s carries %s and plans %s", artifact.ID, artifact.Version, artifact.PlannedVersion)
		}
		if artifact.Identity != distribution.PlanIdentity(artifact.ID, artifact.PlannedVersion) {
			t.Fatalf("%s carries %s and its plan stand-in is %s", artifact.ID, artifact.Identity, distribution.PlanIdentity(artifact.ID, artifact.PlannedVersion))
		}
	}
}

func TestEveryRoleManifestReferenceResolvesThroughTheDistribution(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	roles, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}

	references := make([]string, 0, 32)
	for _, artifact := range roles.Artifacts {
		references = append(references, artifact.ID)
	}
	for _, family := range roles.Families {
		references = append(references, family.Artifact)
		references = append(references, family.Packages...)
	}
	for _, management := range roles.ManagementRoles {
		references = append(references, management.Artifact)
		references = append(references, management.Packages...)
	}
	for _, action := range roles.NativeActions {
		references = append(references, action.Artifact)
	}
	if len(references) == 0 {
		t.Fatal("the declared starter set names no artifact at all")
	}

	for _, id := range references {
		reference, err := manifest.Resolve(id)
		if err != nil {
			t.Fatalf("resolve %q through the distribution manifest: %v", id, err)
		}
		if reference.Identity == "" || !strings.HasPrefix(reference.PayloadRoot, manifest.PayloadRoot+"/") {
			t.Fatalf("reference %q carries no pinned identity or payload root: %+v", id, reference)
		}
	}
}

func TestAnUnpinnedArtifactReferenceIsRefused(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}

	_, err = manifest.Resolve("kafka")
	requireRefusal(t, err, distribution.CodeUnknownArtifact)
}

func TestNoArtifactIdentityIsPinnedOutsideTheDistributionManifest(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}

	pinned := make(map[string]string, len(manifest.Artifacts))
	for _, artifact := range manifest.Artifacts {
		pinned[artifact.Identity] = artifact.ID
	}

	err = filepath.Walk(repositoryRootPath, func(path string, entry os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == ".worktrees" {
				return filepath.SkipDir
			}
			return nil
		}
		if path == manifestPath {
			return nil
		}
		source, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for identity, id := range pinned {
			if strings.Contains(string(source), identity) {
				t.Fatalf("%s pins the identity of %s outside the distribution manifest", path, id)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the repository: %v", err)
	}
}

func TestABundleIdentityIsTheDigestOfItsContent(t *testing.T) {
	digest, err := distribution.ContentDigest([]distribution.Entry{
		{Path: "bin/hdfs", Content: []byte("#!/bin/sh\n")},
		{Path: "NOTICE", Content: []byte("notice\n")},
	})
	if err != nil {
		t.Fatalf("digest a bundle: %v", err)
	}

	const known = "sha256:bb4f497b43d287f43ee1b7e85a4818204a034d81b85dc07d7aaa255b9bbb6642"
	if digest != known {
		t.Fatalf("digest = %s, want %s", digest, known)
	}
}

func TestAnIdentityPublishedTwiceIsRefused(t *testing.T) {
	source, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read the pinned distribution: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode the pinned distribution: %v", err)
	}
	artifacts := document["artifacts"].([]any)
	first := artifacts[0].(map[string]any)
	second := artifacts[1].(map[string]any)
	second["id"] = first["id"]
	second["identity"] = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the mutated distribution: %v", err)
	}
	_, err = distribution.Parse(body, schemaSource(t))
	requireRefusal(t, err, distribution.CodeIdentityImmutable)
}

func signedSource(t *testing.T, keyID string, source []byte) (distribution.Signature, distribution.Trust) {
	t.Helper()

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("draw a signing key: %v", err)
	}
	trust, err := distribution.NewTrust(distribution.Key{ID: keyID, PublicKey: public})
	if err != nil {
		t.Fatalf("admit a trust material: %v", err)
	}
	return distribution.Signature{KeyID: keyID, Bytes: ed25519.Sign(private, source)}, trust
}

func TestASignatureFromAnAdmittedKeyVerifiesOffline(t *testing.T) {
	source := []byte(`{"schema_version":1}`)
	signature, trust := signedSource(t, "test-release", source)

	if err := distribution.VerifySignature(source, signature, trust); err != nil {
		t.Fatalf("verify a signature over the manifest bytes: %v", err)
	}
}

func TestASignatureFromAKeyTheTrustDoesNotPinIsRefused(t *testing.T) {
	source := []byte(`{"schema_version":1}`)
	signature, _ := signedSource(t, "test-release", source)
	_, other := signedSource(t, "other-release", source)

	err := distribution.VerifySignature(source, signature, other)
	requireRefusal(t, err, distribution.CodeUntrustedKey)
}

func TestASignatureOverOtherBytesIsRefused(t *testing.T) {
	signature, trust := signedSource(t, "test-release", []byte(`{"schema_version":1}`))

	err := distribution.VerifySignature([]byte(`{"schema_version":2}`), signature, trust)
	requireRefusal(t, err, distribution.CodeSignatureInvalid)
}

func TestTheFixedTrustedMaterialsRefuseAForeignSignature(t *testing.T) {
	source := []byte(`{"schema_version":1}`)
	signature, _ := signedSource(t, "test-release", source)

	if len(distribution.PinnedTrust().KeyIDs()) == 0 {
		t.Fatal("the distribution ships no fixed trusted material")
	}
	err := distribution.VerifySignature(source, signature, distribution.PinnedTrust())
	requireRefusal(t, err, distribution.CodeUntrustedKey)
}

func TestAManifestIsParsedOnlyAfterItsSignatureVerifies(t *testing.T) {
	source := nonPlanSource(t)
	signature, trust := signedSource(t, "test-release", source)

	manifest, err := distribution.Verified(source, schemaSource(t), signature, trust)
	if err != nil {
		t.Fatalf("verify and parse the signed manifest: %v", err)
	}
	if len(manifest.Artifacts) != 2 {
		t.Fatalf("artifacts = %d, want 2", len(manifest.Artifacts))
	}

	tampered := bytes.Replace(source, []byte("test-r1"), []byte("test-r2"), 1)
	_, err = distribution.Verified(tampered, schemaSource(t), signature, trust)
	requireRefusal(t, err, distribution.CodeSignatureInvalid)
}

func nonPlanSource(t *testing.T) []byte {
	t.Helper()

	manifest, _ := testDistribution(t)
	source, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode the test distribution: %v", err)
	}
	return source
}

func testArtifact(t *testing.T, id string, entries []distribution.Entry) distribution.Artifact {
	t.Helper()

	identity, err := distribution.ContentDigest(entries)
	if err != nil {
		t.Fatalf("digest the payload of %s: %v", id, err)
	}
	return distribution.Artifact{
		ID:             id,
		Kind:           distribution.KindComponentBundle,
		Version:        "1.0.0",
		PlannedVersion: "1.0.0",
		Identity:       identity,
		Manifest:       "bundle-manifest.json",
		Notices:        []string{"NOTICE"},
		Sources:        []string{id + "-source"},
		Evidence: []distribution.Evidence{{
			ID:     id + "-inventory",
			Kind:   distribution.EvidenceInventory,
			Tool:   "syft",
			Scope:  distribution.ScopeIntegrityAid,
			Digest: "sha256:" + strings.Repeat("0", 64),
		}},
	}
}

func testDefinitionPin() definition.Pin {
	return definition.Pin{
		ID:       "zookeeper",
		Major:    1,
		Adapter:  definition.Adapter{ID: "zookeeper", Major: 1},
		Document: documentDigest([]byte("{}\n")),
	}
}

func testDistribution(t *testing.T) (distribution.Manifest, distribution.Media) {
	t.Helper()

	one := []distribution.Entry{{Path: "bin/one", Content: []byte("one\n")}}
	two := []distribution.Entry{{Path: "bin/two", Content: []byte("two\n")}}
	document := distribution.Manifest{
		SchemaVersion: distribution.SchemaVersion,
		Distribution:  distribution.Release{ID: "odh-test", Version: "0.0.1"},
		MediaRevision: "test-r1",
		PayloadRoot:   "/opt/odh/bundles",
		AdmittedCells: []distribution.Cell{{OSID: "rhel", OSMajor: 9, Arch: "x86_64"}},
		Artifacts:     []distribution.Artifact{testArtifact(t, "one", one), testArtifact(t, "two", two)},
		Definitions: []definition.Pin{
			testDefinitionPin(),
		},
		PlacedDocuments: []distribution.Document{
			{ID: "role-manifest", Digest: documentDigest([]byte("{}\n"))},
		},
	}
	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the test distribution: %v", err)
	}
	manifest, err := distribution.Parse(body, schemaSource(t))
	if err != nil {
		t.Fatalf("parse the test distribution: %v", err)
	}
	media := distribution.Media{
		Revision: "test-r1",
		Claim:    distribution.ClaimFullDistribution,
		Bundles: []distribution.MediaBundle{
			{ID: "one", Entries: one},
			{ID: "two", Entries: two},
		},
	}
	return manifest, media
}

func TestAMediaSetThatReproducesEveryPinnedIdentityVerifies(t *testing.T) {
	manifest, media := testDistribution(t)

	if err := manifest.Verify(media); err != nil {
		t.Fatalf("verify the delivered media set: %v", err)
	}
}

func TestADeclaredSubsetVerifiesWithoutClaimingTheDistribution(t *testing.T) {
	manifest, media := testDistribution(t)
	media.Claim = distribution.ClaimSubset
	media.Bundles = media.Bundles[:1]

	if err := manifest.Verify(media); err != nil {
		t.Fatalf("verify a declared subset: %v", err)
	}
}

func TestTheDeliveredMediaIsRefused(t *testing.T) {
	cases := []struct {
		name   string
		code   string
		mutate func(media *distribution.Media)
	}{
		{
			name: "a damaged set",
			code: distribution.CodeMediaDamaged,
			mutate: func(media *distribution.Media) {
				media.Bundles[1].Entries = nil
			},
		},
		{
			name: "a payload reaching above its bundle",
			code: distribution.CodeMediaDamaged,
			mutate: func(media *distribution.Media) {
				media.Bundles[1].Entries = []distribution.Entry{{Path: "../etc/passwd", Content: []byte("root\n")}}
			},
		},
		{
			name: "a mismatched digest",
			code: distribution.CodeDigestMismatch,
			mutate: func(media *distribution.Media) {
				media.Bundles[1].Entries = []distribution.Entry{{Path: "bin/two", Content: []byte("two!\n")}}
			},
		},
		{
			name: "a mismatched media revision",
			code: distribution.CodeMediaRevision,
			mutate: func(media *distribution.Media) {
				media.Revision = "test-r2"
			},
		},
		{
			name: "a subset claiming to be the full distribution",
			code: distribution.CodeSubsetClaimsFull,
			mutate: func(media *distribution.Media) {
				media.Bundles = media.Bundles[:1]
			},
		},
		{
			name: "material the distribution does not pin",
			code: distribution.CodeUnknownArtifact,
			mutate: func(media *distribution.Media) {
				media.Bundles = append(media.Bundles, distribution.MediaBundle{ID: "three", Entries: []distribution.Entry{{Path: "bin/three", Content: []byte("three\n")}}})
			},
		},
		{
			name: "a claim outside the two admitted ones",
			code: distribution.CodeUnknownClaim,
			mutate: func(media *distribution.Media) {
				media.Claim = "everything"
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifest, media := testDistribution(t)
			tc.mutate(&media)

			err := manifest.Verify(media)
			requireRefusal(t, err, tc.code)
		})
	}
}

func TestEveryPinnedEvidenceReferenceIsAnIntegrityAid(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}

	for _, artifact := range manifest.Artifacts {
		for _, evidence := range artifact.Evidence {
			if evidence.Scope != distribution.ScopeIntegrityAid {
				t.Fatalf("%s carries %s scoped %q, want an integrity aid", artifact.ID, evidence.ID, evidence.Scope)
			}
		}
	}
}

func TestAnAidClaimingLegalClearanceIsRefused(t *testing.T) {
	manifest, _ := testDistribution(t)
	manifest.Artifacts[0].Evidence[0].Scope = "legal_clearance"

	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode the mutated distribution: %v", err)
	}
	_, err = distribution.Parse(body, schemaSource(t))
	requireRefusal(t, err, distribution.CodeAidClaimsClearance)
}

func TestABundleReferenceReachingAboveItsPayloadIsRefused(t *testing.T) {
	manifest, _ := testDistribution(t)
	manifest.Artifacts[0].Manifest = "../bundle-manifest.json"

	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode the mutated distribution: %v", err)
	}
	_, err = distribution.Parse(body, schemaSource(t))
	requireRefusal(t, err, distribution.CodePathTraversal)
}

func TestTheAdmittedCellsArePinned(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}

	if !manifest.Admits("rhel", 9, "x86_64") {
		t.Fatal("the pinned distribution does not admit the EL9 cell it must support")
	}
	if manifest.Admits("rhel", 9, "aarch64") {
		t.Fatal("the pinned distribution admits an architecture it does not pin")
	}
	if manifest.Admits("debian", 9, "x86_64") {
		t.Fatal("the pinned distribution admits an operating system it does not pin")
	}
}

func TestAnIdentityThatIsNotADigestIsRefused(t *testing.T) {
	manifest, _ := testDistribution(t)
	manifest.Artifacts[0].Identity = "hadoop-3.5.0"

	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode the mutated distribution: %v", err)
	}
	_, err = distribution.Parse(body, schemaSource(t))
	requireRefusal(t, err, distribution.CodeSchema)
}
