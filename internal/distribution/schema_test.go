package distribution_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func compileSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()

	var document any
	if err := json.Unmarshal(schemaSource(t), &document); err != nil {
		t.Fatalf("parse the published schema: %v", err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("distribution-manifest.schema.json", document); err != nil {
		t.Fatalf("add the published schema: %v", err)
	}
	schema, err := compiler.Compile("distribution-manifest.schema.json")
	if err != nil {
		t.Fatalf("compile the published schema: %v", err)
	}
	return schema
}

func validate(t *testing.T, document map[string]any) error {
	t.Helper()

	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the distribution: %v", err)
	}
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode the distribution: %v", err)
	}
	return compileSchema(t).Validate(decoded)
}

func pinnedDistribution(t *testing.T) map[string]any {
	t.Helper()

	source, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read the pinned distribution: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode the pinned distribution: %v", err)
	}
	return document
}

func pinnedArtifact(t *testing.T, document map[string]any, id string) map[string]any {
	t.Helper()

	for _, entry := range document["artifacts"].([]any) {
		artifact := entry.(map[string]any)
		if artifact["id"] == id {
			return artifact
		}
	}
	t.Fatalf("the pinned distribution has no artifact %q", id)
	return nil
}

func TestThePinnedDistributionSatisfiesThePublishedSchema(t *testing.T) {
	if err := validate(t, pinnedDistribution(t)); err != nil {
		t.Fatalf("the published schema rejected the pinned distribution: %v", err)
	}
}

func TestTheSchemaAdmitsAPlanOnlyArtifactWithNoEvidence(t *testing.T) {
	document := pinnedDistribution(t)
	document["plan_only"] = true
	pinnedArtifact(t, document, "hadoop")["evidence"] = []any{}

	if err := validate(t, document); err != nil {
		t.Fatalf("the published schema refused a plan artifact with no evidence: %v", err)
	}
}

func TestTheSchemaRefusesAShapeItCannotAdmit(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, document map[string]any)
	}{
		{
			name: "unknown key",
			mutate: func(t *testing.T, document map[string]any) {
				document["kernel"] = "5.14"
			},
		},
		{
			name: "no plan state",
			mutate: func(t *testing.T, document map[string]any) {
				delete(document, "plan_only")
			},
		},
		{
			name: "unknown schema version",
			mutate: func(t *testing.T, document map[string]any) {
				document["schema_version"] = 2
			},
		},
		{
			name: "media revision carrying a wildcard",
			mutate: func(t *testing.T, document map[string]any) {
				document["media_revision"] = "1.0.0-*"
			},
		},
		{
			name: "payload root that is not absolute",
			mutate: func(t *testing.T, document map[string]any) {
				document["payload_root"] = "opt/odh/bundles"
			},
		},
		{
			name: "cell outside the admitted operating systems",
			mutate: func(t *testing.T, document map[string]any) {
				document["admitted_cells"].([]any)[0].(map[string]any)["os_id"] = "debian"
			},
		},
		{
			name: "cell outside the admitted majors",
			mutate: func(t *testing.T, document map[string]any) {
				document["admitted_cells"].([]any)[0].(map[string]any)["os_major"] = 7
			},
		},
		{
			name: "cell outside the admitted architectures",
			mutate: func(t *testing.T, document map[string]any) {
				document["admitted_cells"].([]any)[0].(map[string]any)["arch"] = "aarch64"
			},
		},
		{
			name: "artifact without a pinned identity",
			mutate: func(t *testing.T, document map[string]any) {
				delete(pinnedArtifact(t, document, "hadoop"), "identity")
			},
		},
		{
			name: "identity that is not a sha256 digest",
			mutate: func(t *testing.T, document map[string]any) {
				pinnedArtifact(t, document, "hadoop")["identity"] = "sha256:hadoop-3.5.0"
			},
		},
		{
			name: "artifact kind outside the admitted kinds",
			mutate: func(t *testing.T, document map[string]any) {
				pinnedArtifact(t, document, "hadoop")["kind"] = "container_image"
			},
		},
		{
			name: "artifact without notices",
			mutate: func(t *testing.T, document map[string]any) {
				delete(pinnedArtifact(t, document, "hadoop"), "notices")
			},
		},
		{
			name: "artifact without source references",
			mutate: func(t *testing.T, document map[string]any) {
				delete(pinnedArtifact(t, document, "hadoop"), "sources")
			},
		},
		{
			name: "artifact without evidence references",
			mutate: func(t *testing.T, document map[string]any) {
				delete(pinnedArtifact(t, document, "hadoop"), "evidence")
			},
		},
		{
			name: "a built artifact with an empty evidence array",
			mutate: func(t *testing.T, document map[string]any) {
				document["plan_only"] = false
			},
		},
		{
			name: "a component bundle without a planned version",
			mutate: func(t *testing.T, document map[string]any) {
				delete(pinnedArtifact(t, document, "hadoop"), "planned_version")
			},
		},
		{
			name: "a runtime without a planned version",
			mutate: func(t *testing.T, document map[string]any) {
				delete(pinnedArtifact(t, document, "spark"), "planned_version")
			},
		},
		{
			name: "an application carrying a planned version",
			mutate: func(t *testing.T, document map[string]any) {
				pinnedArtifact(t, document, "odh-manager")["planned_version"] = "0.1.0"
			},
		},
		{
			name: "a deviation missing a part",
			mutate: func(t *testing.T, document map[string]any) {
				pinnedArtifact(t, document, "hadoop")["deviation"] = map[string]any{
					"planned_version": "3.5.0",
					"verification":    "the planned bundle failed",
					"version":         "3.4.0",
					"decision":        "ADR-0032",
					"date":            "2026-12-09",
					"artifacts":       []any{"hadoop"},
				}
			},
		},
		{
			name: "a deviation date outside the calendar shape",
			mutate: func(t *testing.T, document map[string]any) {
				pinnedArtifact(t, document, "hadoop")["deviation"] = map[string]any{
					"planned_version": "3.5.0",
					"verification":    "the planned bundle failed",
					"version":         "3.4.0",
					"compatibility":   "the same client and server band",
					"decision":        "ADR-0032",
					"date":            "9 December 2026",
					"artifacts":       []any{"hadoop"},
				}
			},
		},
		{
			name: "a deviation naming no artifact that moved with it",
			mutate: func(t *testing.T, document map[string]any) {
				pinnedArtifact(t, document, "hadoop")["deviation"] = map[string]any{
					"planned_version": "3.5.0",
					"verification":    "the planned bundle failed",
					"version":         "3.4.0",
					"compatibility":   "the same client and server band",
					"decision":        "ADR-0032",
					"date":            "2026-12-09",
					"artifacts":       []any{},
				}
			},
		},
		{
			name: "evidence kind outside the three aids",
			mutate: func(t *testing.T, document map[string]any) {
				pinnedArtifact(t, document, "hadoop")["evidence"] = []any{map[string]any{
					"id":     "hadoop-inventory",
					"kind":   "legal_opinion",
					"tool":   "syft",
					"scope":  "integrity_aid",
					"digest": "sha256:" + strings.Repeat("0", 64),
				}}
			},
		},
		{
			name: "placed document without a pinned digest",
			mutate: func(t *testing.T, document map[string]any) {
				document["placed_documents"].([]any)[0].(map[string]any)["digest"] = "role-manifest-1.0.0"
			},
		},
		{
			name: "placed document that is not declared",
			mutate: func(t *testing.T, document map[string]any) {
				delete(document, "placed_documents")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			document := pinnedDistribution(t)
			tc.mutate(t, document)
			if err := validate(t, document); err == nil {
				t.Fatal("the published schema accepted a shape it must refuse")
			}
		})
	}
}
