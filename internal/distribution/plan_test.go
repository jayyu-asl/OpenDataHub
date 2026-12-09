package distribution_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

const (
	definitionsRootPath = "../../contracts/definitions"
	adrRootPath         = "../../docs/adr"
)

var adrReference = regexp.MustCompile(`^ADR-([0-9]{4})$`)

func planEvidence(id string) []distribution.Evidence {
	return []distribution.Evidence{{
		ID:     id + "-checksum",
		Kind:   distribution.EvidenceChecksum,
		Tool:   "sha256sum",
		Scope:  distribution.ScopeIntegrityAid,
		Digest: "sha256:" + strings.Repeat("0", 64),
	}}
}

func planArtifact(id, kind, version, planned string) distribution.Artifact {
	return distribution.Artifact{
		ID:             id,
		Kind:           kind,
		Version:        version,
		PlannedVersion: planned,
		Identity:       distribution.PlanIdentity(id, version),
		Manifest:       "bundle-manifest.json",
		Notices:        []string{"NOTICE"},
		Sources:        []string{id + "-source"},
		Evidence:       planEvidence(id),
	}
}

func applicationArtifact(id, version string) distribution.Artifact {
	artifact := planArtifact(id, distribution.KindApplication, version, "")
	return artifact
}

func planDistribution() distribution.Manifest {
	return distribution.Manifest{
		SchemaVersion: distribution.SchemaVersion,
		Distribution:  distribution.Release{ID: "odh-test", Version: "0.1.0"},
		MediaRevision: "0.1.0-r1",
		PlanOnly:      true,
		PayloadRoot:   "/opt/odh/bundles",
		AdmittedCells: []distribution.Cell{{OSID: "rhel", OSMajor: 9, Arch: "x86_64"}},
		Artifacts: []distribution.Artifact{
			planArtifact("one", distribution.KindComponentBundle, "3.5.0", "3.5.0"),
			planArtifact("two", distribution.KindRuntime, "17", "17"),
			applicationArtifact("app", "0.1.0"),
		},
	}
}

func planCheck(t *testing.T) distribution.PlanCheck {
	t.Helper()

	return distribution.PlanCheck{
		References: []string{"one"},
		ResolveDecision: func(decision string) error {
			if decision != "ADR-0032" {
				return errors.New("no such decision")
			}
			return nil
		},
		Today: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
	}
}

func deviationOf(planned, version string) *distribution.Deviation {
	return &distribution.Deviation{
		PlannedVersion: planned,
		Verification:   "the planned build failed the conformance gate",
		Version:        version,
		Compatibility:  "the replacement shares the plan's client and server band",
		Decision:       "ADR-0032",
		Date:           "2026-12-09",
		Artifacts:      []string{"one", "role-manifest"},
	}
}

func TestThePlanIsVerifiedWhenEveryArtifactCarriesItsPlannedVersion(t *testing.T) {
	manifest := planDistribution()

	if err := manifest.VerifyPlan(planCheck(t)); err != nil {
		t.Fatalf("verify the plan: %v", err)
	}
}

func TestAPlanArtifactWhoseVersionDiffersWithoutADeviationFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.PlanOnly = false
	manifest.Artifacts[0].Version = "3.4.0"
	manifest.Artifacts[0].Identity = distribution.PlanIdentity("one", "3.4.0")

	err := manifest.VerifyPlan(planCheck(t))
	requireRefusal(t, err, distribution.CodePlannedDrift)
}

func TestAPlanArtifactWhoseVersionDiffersWithACompleteDeviationPassesTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.PlanOnly = false
	manifest.Artifacts[0].Version = "3.4.0"
	manifest.Artifacts[0].Identity = distribution.PlanIdentity("one", "3.4.0")
	manifest.Artifacts[0].Deviation = deviationOf("3.5.0", "3.4.0")

	if err := manifest.VerifyPlan(planCheck(t)); err != nil {
		t.Fatalf("verify a recorded deviation: %v", err)
	}
}

func TestAPlanArtifactStandInIsDerivedFromItsPlannedVersion(t *testing.T) {
	manifest := planDistribution()
	manifest.Artifacts[0].Version = "3.4.0"
	manifest.Artifacts[0].Identity = distribution.PlanIdentity("one", "3.5.0")
	manifest.Artifacts[0].Deviation = deviationOf("3.5.0", "3.4.0")

	if err := manifest.VerifyPlan(planCheck(t)); err != nil {
		t.Fatalf("verify a plan artifact whose stand-in follows the planned version: %v", err)
	}
}

func TestADeviationMissingAnyOneOfItsSevenPartsFailsTheCheck(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(deviation *distribution.Deviation)
		code   string
	}{
		{
			name:   "no planned version",
			mutate: func(deviation *distribution.Deviation) { deviation.PlannedVersion = "" },
			code:   distribution.CodeDeviationIncomplete,
		},
		{
			name:   "no verification",
			mutate: func(deviation *distribution.Deviation) { deviation.Verification = "" },
			code:   distribution.CodeDeviationIncomplete,
		},
		{
			name:   "no replacement version",
			mutate: func(deviation *distribution.Deviation) { deviation.Version = "" },
			code:   distribution.CodeDeviationIncomplete,
		},
		{
			name:   "no compatibility reason",
			mutate: func(deviation *distribution.Deviation) { deviation.Compatibility = "" },
			code:   distribution.CodeDeviationIncomplete,
		},
		{
			name:   "no decision",
			mutate: func(deviation *distribution.Deviation) { deviation.Decision = "" },
			code:   distribution.CodeDeviationIncomplete,
		},
		{
			name:   "no date",
			mutate: func(deviation *distribution.Deviation) { deviation.Date = "" },
			code:   distribution.CodeDeviationIncomplete,
		},
		{
			name:   "no moved artifact",
			mutate: func(deviation *distribution.Deviation) { deviation.Artifacts = nil },
			code:   distribution.CodeDeviationIncomplete,
		},
		{
			name:   "the artifact itself not named as moved",
			mutate: func(deviation *distribution.Deviation) { deviation.Artifacts = []string{"role-manifest"} },
			code:   distribution.CodeDeviationIncomplete,
		},
		{
			name:   "a date that does not parse",
			mutate: func(deviation *distribution.Deviation) { deviation.Date = "9 December 2026" },
			code:   distribution.CodeDeviationDate,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifest := planDistribution()
			manifest.PlanOnly = false
			manifest.Artifacts[0].Version = "3.4.0"
			manifest.Artifacts[0].Identity = distribution.PlanIdentity("one", "3.4.0")
			deviation := deviationOf("3.5.0", "3.4.0")
			tc.mutate(deviation)
			manifest.Artifacts[0].Deviation = deviation

			err := manifest.VerifyPlan(planCheck(t))
			requireRefusal(t, err, tc.code)
		})
	}
}

func TestAPlanArtifactWhoseDeviationNamesAnotherPlanFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.PlanOnly = false
	manifest.Artifacts[0].Version = "3.4.0"
	manifest.Artifacts[0].Identity = distribution.PlanIdentity("one", "3.4.0")
	manifest.Artifacts[0].Deviation = deviationOf("3.6.0", "3.4.0")

	err := manifest.VerifyPlan(planCheck(t))
	requireRefusal(t, err, distribution.CodePlannedDrift)
}

func TestAPlanArtifactWhoseDeviationNamesAnotherReplacementFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.PlanOnly = false
	manifest.Artifacts[0].Version = "3.4.0"
	manifest.Artifacts[0].Identity = distribution.PlanIdentity("one", "3.4.0")
	manifest.Artifacts[0].Deviation = deviationOf("3.5.0", "3.4.1")

	err := manifest.VerifyPlan(planCheck(t))
	requireRefusal(t, err, distribution.CodePlannedDrift)
}

func TestADeviationDatedAfterTodayFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.PlanOnly = false
	manifest.Artifacts[0].Version = "3.4.0"
	manifest.Artifacts[0].Identity = distribution.PlanIdentity("one", "3.4.0")
	deviation := deviationOf("3.5.0", "3.4.0")
	deviation.Date = "2026-12-11"
	manifest.Artifacts[0].Deviation = deviation

	err := manifest.VerifyPlan(planCheck(t))
	requireRefusal(t, err, distribution.CodeDeviationDate)
}

func TestADeviationWhoseDecisionDoesNotResolveFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.PlanOnly = false
	manifest.Artifacts[0].Version = "3.4.0"
	manifest.Artifacts[0].Identity = distribution.PlanIdentity("one", "3.4.0")
	deviation := deviationOf("3.5.0", "3.4.0")
	deviation.Decision = "ADR-9999"
	manifest.Artifacts[0].Deviation = deviation

	err := manifest.VerifyPlan(planCheck(t))
	requireRefusal(t, err, distribution.CodeDeviationDecision)
}

func TestAnExternallyVersionedArtifactWithoutAPlanValueFailsTheCheck(t *testing.T) {
	for _, kind := range []string{distribution.KindComponentBundle, distribution.KindRuntime} {
		t.Run(kind, func(t *testing.T) {
			manifest := planDistribution()
			manifest.Artifacts[0].Kind = kind
			manifest.Artifacts[0].PlannedVersion = ""

			err := manifest.VerifyPlan(planCheck(t))
			requireRefusal(t, err, distribution.CodePlannedMissing)
		})
	}
}

func TestADefinitionThatNamesAnArtifactTheManifestDoesNotPinFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	review := planCheck(t)
	review.References = []string{"one", "three"}

	err := manifest.VerifyPlan(review)
	requireRefusal(t, err, distribution.CodeUnknownArtifact)
}

func TestAComponentBundleNoDefinitionReferencesFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.Artifacts = append(manifest.Artifacts, planArtifact("three", distribution.KindComponentBundle, "4.0.0", "4.0.0"))

	err := manifest.VerifyPlan(planCheck(t))
	requireRefusal(t, err, distribution.CodeUnreferencedBundle)
}

func TestAnApplicationThatDivergesFromTheDistributionVersionFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.Artifacts[2].Version = "0.1.1"
	manifest.Artifacts[2].Identity = distribution.PlanIdentity("app", "0.1.1")

	err := manifest.VerifyPlan(planCheck(t))
	requireRefusal(t, err, distribution.CodeReleaseScheme)
}

func TestAnApplicationThatCarriesAPlannedVersionFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.Artifacts[2].PlannedVersion = "0.1.0"

	err := manifest.VerifyPlan(planCheck(t))
	requireRefusal(t, err, distribution.CodeReleaseScheme)
}

func TestAReleaseVersionOutsideTheSchemeFailsTheCheck(t *testing.T) {
	cases := []struct {
		name     string
		version  string
		revision string
	}{
		{name: "a completed product version", version: "1.0.0", revision: "1.0.0-r1"},
		{name: "a scheme with no feature release", version: "0.0.1", revision: "0.0.1-r0"},
		{name: "a revision that names another release", version: "0.1.0", revision: "0.1.0-r2"},
		{name: "a revision with no release marker", version: "0.1.0", revision: "0.1.0"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifest := planDistribution()
			manifest.Distribution.Version = tc.version
			manifest.MediaRevision = tc.revision
			manifest.Artifacts[2].Version = tc.version
			manifest.Artifacts[2].Identity = distribution.PlanIdentity("app", tc.version)

			err := manifest.VerifyPlan(planCheck(t))
			requireRefusal(t, err, distribution.CodeReleaseScheme)
		})
	}
}

func TestAPlanArtifactWhoseIdentityIsNotItsStandInFailsTheCheck(t *testing.T) {
	manifest := planDistribution()
	manifest.Artifacts[0].Identity = "sha256:" + strings.Repeat("0", 64)

	err := manifest.VerifyPlan(planCheck(t))
	requireRefusal(t, err, distribution.CodePlanIdentity)
}

func TestTheCheckedInManifestCarriesThePlannedMatrix(t *testing.T) {
	manifest, err := distribution.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	if !manifest.PlanOnly {
		t.Fatal("the checked-in manifest is not marked as a plan, and no built artifact exists yet")
	}

	review := distribution.PlanCheck{
		References:      shippedDefinitionReferences(t),
		ResolveDecision: resolveDecisionReference,
		Today:           time.Now().UTC(),
	}
	if err := manifest.VerifyPlan(review); err != nil {
		t.Fatalf("the checked-in manifest is not the planned matrix: %v", err)
	}
}

func shippedDefinitionReferences(t *testing.T) []string {
	t.Helper()

	entries, err := os.ReadDir(definitionsRootPath)
	if err != nil {
		t.Fatalf("read the definitions directory: %v", err)
	}
	references := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || filepath.Ext(name) != ".json" || name == "definition.schema.json" {
			continue
		}
		source, err := os.ReadFile(filepath.Join(definitionsRootPath, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		var document struct {
			Artifact string `json:"artifact"`
		}
		if err := json.Unmarshal(source, &document); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		if document.Artifact == "" {
			t.Fatalf("%s names no artifact", name)
		}
		references = append(references, document.Artifact)
	}
	if len(references) == 0 {
		t.Fatal("the definitions directory carries no definition")
	}
	return references
}

func resolveDecisionReference(decision string) error {
	if strings.HasPrefix(decision, "https://github.com/jayyu-asl/OpenDataHub/issues/") {
		return nil
	}
	match := adrReference.FindStringSubmatch(decision)
	if match == nil {
		return errors.New("a decision is an ADR-NNNN reference or an issue URL")
	}
	files, err := filepath.Glob(filepath.Join(adrRootPath, match[1]+"-*.md"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("no ADR file carries that number")
	}
	return nil
}
