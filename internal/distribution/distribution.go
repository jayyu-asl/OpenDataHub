package distribution

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

const (
	SchemaVersion = 1

	KindApplication       = "application"
	KindAgent             = "agent"
	KindDefinition        = "definition"
	KindExecutableAdapter = "executable_adapter"
	KindComponentBundle   = "component_bundle"
	KindRuntime           = "runtime"
	EvidenceInventory     = "inventory"
	EvidenceVulnerability = "vulnerability_check"
	EvidenceChecksum      = "checksum"
	ScopeIntegrityAid     = "integrity_aid"
	ClaimFullDistribution = "full_distribution"
	ClaimSubset           = "subset"
	digestPrefix          = "sha256:"
	digestHexLength       = 64
	directoryDigestLength = 12
	schemaResourceName    = "distribution-manifest.schema.json"
)

const (
	CodeUnreadable         = "manifest_unreadable"
	CodeSchema             = "manifest_schema"
	CodeUnknownArtifact    = "unknown_artifact"
	CodeIdentityImmutable  = "identity_immutable"
	CodeUntrustedKey       = "untrusted_key"
	CodeSignatureInvalid   = "signature_invalid"
	CodeMediaRevision      = "media_revision_mismatch"
	CodeMediaDamaged       = "media_damaged"
	CodeDigestMismatch     = "digest_mismatch"
	CodeSubsetClaimsFull   = "subset_claims_full"
	CodeUnknownClaim       = "unknown_media_claim"
	CodeAidClaimsClearance = "aid_claims_clearance"
	CodeTrustMaterial      = "invalid_trust_material"
	CodePathTraversal      = "path_traversal"
	CodeUnknownDocument    = "unknown_document"
)

type Refusal struct {
	Code   string
	Detail string
}

func (r *Refusal) Error() string {
	return "distribution: " + r.Code + ": " + r.Detail
}

func refuse(code, format string, args ...any) error {
	return &Refusal{Code: code, Detail: fmt.Sprintf(format, args...)}
}

type Release struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type Cell struct {
	OSID    string `json:"os_id"`
	OSMajor int    `json:"os_major"`
	Arch    string `json:"arch"`
}

type Evidence struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Tool   string `json:"tool"`
	Scope  string `json:"scope"`
	Digest string `json:"digest"`
}

type Artifact struct {
	ID             string     `json:"id"`
	Kind           string     `json:"kind"`
	Version        string     `json:"version"`
	PlannedVersion string     `json:"planned_version,omitempty"`
	Identity       string     `json:"identity"`
	Manifest       string     `json:"manifest"`
	Notices        []string   `json:"notices"`
	Sources        []string   `json:"sources"`
	Evidence       []Evidence `json:"evidence"`
	Deviation      *Deviation `json:"deviation,omitempty"`
}

type Deviation struct {
	PlannedVersion string   `json:"planned_version"`
	Verification   string   `json:"verification"`
	Version        string   `json:"version"`
	Compatibility  string   `json:"compatibility"`
	Decision       string   `json:"decision"`
	Date           string   `json:"date"`
	Artifacts      []string `json:"artifacts"`
}

type Manifest struct {
	SchemaVersion   int              `json:"schema_version"`
	Distribution    Release          `json:"distribution"`
	MediaRevision   string           `json:"media_revision"`
	PlanOnly        bool             `json:"plan_only"`
	PayloadRoot     string           `json:"payload_root"`
	AdmittedCells   []Cell           `json:"admitted_cells"`
	Artifacts       []Artifact       `json:"artifacts"`
	Definitions     []definition.Pin `json:"definitions"`
	PlacedDocuments []Document       `json:"placed_documents"`
}

type Reference struct {
	ID          string
	Kind        string
	Version     string
	Identity    string
	Directory   string
	PayloadRoot string
}

type Resolver interface {
	Resolve(artifactID string) (Reference, error)
}

func (m Manifest) Resolve(artifactID string) (Reference, error) {
	for _, artifact := range m.Artifacts {
		if artifact.ID != artifactID {
			continue
		}
		directory := directoryOf(artifact)
		return Reference{
			ID:          artifact.ID,
			Kind:        artifact.Kind,
			Version:     artifact.Version,
			Identity:    artifact.Identity,
			Directory:   directory,
			PayloadRoot: m.PayloadRoot + "/" + directory,
		}, nil
	}
	return Reference{}, refuse(CodeUnknownArtifact, "the distribution pins no artifact: %s", artifactID)
}

func (m Manifest) Admits(osID string, osMajor int, arch string) bool {
	for _, cell := range m.AdmittedCells {
		if cell.OSID == osID && cell.OSMajor == osMajor && cell.Arch == arch {
			return true
		}
	}
	return false
}

func directoryOf(artifact Artifact) string {
	digest := strings.TrimPrefix(artifact.Identity, digestPrefix)
	if len(digest) > directoryDigestLength {
		digest = digest[:directoryDigestLength]
	}
	return artifact.ID + "-" + artifact.Version + "-" + digest
}

func wellFormedDigest(value string) bool {
	digest := strings.TrimPrefix(value, digestPrefix)
	if len(value) == len(digest) || len(digest) != digestHexLength {
		return false
	}
	for _, char := range digest {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

type Entry struct {
	Path    string
	Content []byte
}

func ContentDigest(entries []Entry) (string, error) {
	if len(entries) == 0 {
		return "", refuse(CodeMediaDamaged, "the payload carries no entry")
	}

	ordered := make([]Entry, len(entries))
	copy(ordered, entries)
	sort.Slice(ordered, func(first, second int) bool { return ordered[first].Path < ordered[second].Path })

	hasher := sha256.New()
	previous := ""
	for _, entry := range ordered {
		if !payloadPath(entry.Path) {
			return "", refuse(CodeMediaDamaged, "the payload names a path outside its bundle: %q", entry.Path)
		}
		if entry.Path == previous {
			return "", refuse(CodeMediaDamaged, "the payload names one path twice: %s", entry.Path)
		}
		previous = entry.Path
		hasher.Write([]byte(entry.Path))
		hasher.Write([]byte{0})
		hasher.Write([]byte(strconv.Itoa(len(entry.Content))))
		hasher.Write([]byte{0})
		hasher.Write(entry.Content)
	}
	return digestPrefix + hex.EncodeToString(hasher.Sum(nil)), nil
}

func payloadPath(path string) bool {
	if path == "" || strings.HasPrefix(path, "/") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

type MediaBundle struct {
	ID      string
	Entries []Entry
}

type Media struct {
	Revision string
	Claim    string
	Bundles  []MediaBundle
}

func (m Manifest) Verify(media Media) error {
	switch media.Claim {
	case ClaimFullDistribution, ClaimSubset:
	default:
		return refuse(CodeUnknownClaim, "the media set claims something outside the two admitted claims: %q", media.Claim)
	}
	if media.Revision != m.MediaRevision {
		return refuse(CodeMediaRevision, "the media set is revision %q and the distribution pins %q", media.Revision, m.MediaRevision)
	}

	pinned := make(map[string]string, len(m.Artifacts))
	for _, artifact := range m.Artifacts {
		pinned[artifact.ID] = artifact.Identity
	}
	delivered := make(map[string]bool, len(media.Bundles))
	for _, bundle := range media.Bundles {
		if _, known := pinned[bundle.ID]; !known {
			return refuse(CodeUnknownArtifact, "the media set carries material the distribution does not pin: %s", bundle.ID)
		}
		if delivered[bundle.ID] {
			return refuse(CodeMediaDamaged, "the media set carries %s twice", bundle.ID)
		}
		delivered[bundle.ID] = true
	}

	if media.Claim == ClaimFullDistribution {
		for _, artifact := range m.Artifacts {
			if !delivered[artifact.ID] {
				return refuse(CodeSubsetClaimsFull, "the media set claims the full distribution without %s", artifact.ID)
			}
		}
	}

	for _, bundle := range media.Bundles {
		identity, err := ContentDigest(bundle.Entries)
		if err != nil {
			return err
		}
		if identity != pinned[bundle.ID] {
			return refuse(CodeDigestMismatch, "the payload of %s reproduces %s and the distribution pins %s", bundle.ID, identity, pinned[bundle.ID])
		}
	}
	return nil
}

func Load(manifestPath, schemaPath string) (Manifest, error) {
	manifestSource, err := os.ReadFile(manifestPath)
	if err != nil {
		return Manifest{}, refuse(CodeUnreadable, "manifest unreadable: %s", manifestPath)
	}
	schemaSource, err := os.ReadFile(schemaPath)
	if err != nil {
		return Manifest{}, refuse(CodeUnreadable, "published schema unreadable: %s", schemaPath)
	}
	return Parse(manifestSource, schemaSource)
}

func Parse(manifestSource, schemaSource []byte) (Manifest, error) {
	schema, err := compileSchema(schemaSource)
	if err != nil {
		return Manifest{}, refuse(CodeSchema, "published schema does not compile: %v", err)
	}

	var document any
	if err := json.Unmarshal(manifestSource, &document); err != nil {
		return Manifest{}, refuse(CodeSchema, "manifest is not JSON: %v", err)
	}
	if err := schema.Validate(document); err != nil {
		return Manifest{}, refuse(CodeSchema, "manifest does not satisfy the published schema: %v", err)
	}

	var manifest Manifest
	if err := json.Unmarshal(manifestSource, &manifest); err != nil {
		return Manifest{}, refuse(CodeSchema, "manifest does not decode: %v", err)
	}
	if err := manifest.check(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func compileSchema(source []byte) (*jsonschema.Schema, error) {
	var document any
	if err := json.Unmarshal(source, &document); err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(schemaResourceName, document); err != nil {
		return nil, err
	}
	return compiler.Compile(schemaResourceName)
}

func (m Manifest) check() error {
	if m.SchemaVersion != SchemaVersion {
		return refuse(CodeSchema, "unsupported schema version: %d", m.SchemaVersion)
	}

	published := make(map[string]string, len(m.Artifacts))
	for _, artifact := range m.Artifacts {
		if identity, declared := published[artifact.ID]; declared {
			return refuse(CodeIdentityImmutable, "artifact %s is already published as %s and cannot be republished as %s", artifact.ID, identity, artifact.Identity)
		}
		published[artifact.ID] = artifact.Identity
		if !wellFormedDigest(artifact.Identity) {
			return refuse(CodeSchema, "artifact %s does not pin a sha256 digest: %q", artifact.ID, artifact.Identity)
		}
		if !payloadPath(artifact.Manifest) {
			return refuse(CodePathTraversal, "artifact %s names a bundle manifest outside its payload: %q", artifact.ID, artifact.Manifest)
		}
		for _, notice := range artifact.Notices {
			if !payloadPath(notice) {
				return refuse(CodePathTraversal, "artifact %s names a notice outside its payload: %q", artifact.ID, notice)
			}
		}
		for _, evidence := range artifact.Evidence {
			if evidence.Scope != ScopeIntegrityAid {
				return refuse(CodeAidClaimsClearance, "%s carries %s scoped %q; an inventory, a scan or a checksum is an integrity aid and never legal clearance or source fulfilment", artifact.ID, evidence.ID, evidence.Scope)
			}
		}
	}

	documents := make(map[string]bool, len(m.PlacedDocuments))
	for _, document := range m.PlacedDocuments {
		if documents[document.ID] {
			return refuse(CodeIdentityImmutable, "document %s is already pinned and cannot be pinned twice", document.ID)
		}
		documents[document.ID] = true
		if !wellFormedDigest(document.Digest) {
			return refuse(CodeSchema, "document %s does not pin a sha256 digest: %q", document.ID, document.Digest)
		}
	}

	definitions := make(map[string]bool, len(m.Definitions))
	for _, pin := range m.Definitions {
		if definitions[pin.ID] {
			return refuse(CodeIdentityImmutable, "definition %s is already pinned and cannot be pinned twice", pin.ID)
		}
		definitions[pin.ID] = true
		if documents[pin.ID] {
			return refuse(CodeIdentityImmutable, "definition %s pins the document the distribution already places under that id", pin.ID)
		}
		if pin.Major < 1 {
			return refuse(CodeSchema, "definition %s pins no major: %d", pin.ID, pin.Major)
		}
		if pin.Adapter.ID == "" || pin.Adapter.Major < 1 {
			return refuse(CodeSchema, "definition %s pins no adapter major: %s@%d", pin.ID, pin.Adapter.ID, pin.Adapter.Major)
		}
		if !wellFormedDigest(pin.Document) {
			return refuse(CodeSchema, "definition %s does not pin a sha256 digest: %q", pin.ID, pin.Document)
		}
	}
	return nil
}
