package distribution

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"time"
)

const (
	CodePlanOnly            = "plan_only"
	CodePlannedMissing      = "planned_version_missing"
	CodePlannedDrift        = "planned_version_drift"
	CodeDeviationIncomplete = "deviation_incomplete"
	CodeDeviationDate       = "deviation_date"
	CodeDeviationDecision   = "deviation_decision"
	CodeUnreferencedBundle  = "unreferenced_bundle"
	CodeReleaseScheme       = "release_scheme"
	CodePlanIdentity        = "plan_identity"

	planIdentityDomain  = "odh-plan-artifact"
	deviationDateLayout = "2006-01-02"
)

var releaseVersionPattern = regexp.MustCompile(`^0\.([1-9][0-9]*)\.([0-9]+)$`)

type PlanCheck struct {
	References      []string
	ResolveDecision func(decision string) error
	Today           time.Time
}

func PlanIdentity(id, version string) string {
	sum := sha256.Sum256([]byte(planIdentityDomain + "\x00" + id + "\x00" + version))
	return digestPrefix + hex.EncodeToString(sum[:])
}

func (m Manifest) VerifyPlan(check PlanCheck) error {
	today := check.Today
	if today.IsZero() {
		today = time.Now().UTC()
	}

	published := make(map[string]Artifact, len(m.Artifacts))
	for _, artifact := range m.Artifacts {
		published[artifact.ID] = artifact
	}

	referenced := make(map[string]bool, len(check.References))
	for _, id := range check.References {
		if _, declared := published[id]; !declared {
			return refuse(CodeUnknownArtifact, "a definition references an artifact the distribution does not pin: %s", id)
		}
		referenced[id] = true
	}

	for _, artifact := range m.Artifacts {
		if artifact.Kind == KindApplication && artifact.PlannedVersion != "" {
			return refuse(CodeReleaseScheme, "application %s carries the planned version %s; an application's plan value is the distribution version", artifact.ID, artifact.PlannedVersion)
		}
		if (artifact.Kind == KindComponentBundle || artifact.Kind == KindRuntime) && artifact.PlannedVersion == "" {
			return refuse(CodePlannedMissing, "artifact %s is a %s and carries no planned version", artifact.ID, artifact.Kind)
		}
		planned := artifact.PlannedVersion
		if planned == "" {
			planned = artifact.Version
		}
		if m.PlanOnly && artifact.Identity != PlanIdentity(artifact.ID, planned) {
			return refuse(CodePlanIdentity, "artifact %s carries %s and its plan stand-in is %s", artifact.ID, artifact.Identity, PlanIdentity(artifact.ID, planned))
		}
		if artifact.PlannedVersion == "" || artifact.Version == artifact.PlannedVersion {
			continue
		}
		if err := verifyDeviation(artifact, check, today); err != nil {
			return err
		}
	}

	for _, artifact := range m.Artifacts {
		if artifact.Kind == KindComponentBundle && !referenced[artifact.ID] {
			return refuse(CodeUnreferencedBundle, "component bundle %s is referenced by no definition", artifact.ID)
		}
	}

	return m.checkReleaseScheme()
}

func verifyDeviation(artifact Artifact, check PlanCheck, today time.Time) error {
	deviation := artifact.Deviation
	if deviation == nil {
		return refuse(CodePlannedDrift, "artifact %s carries %s and the plan pins %s with no deviation record", artifact.ID, artifact.Version, artifact.PlannedVersion)
	}

	for _, part := range []struct {
		name  string
		value string
	}{
		{"planned_version", deviation.PlannedVersion},
		{"verification", deviation.Verification},
		{"version", deviation.Version},
		{"compatibility", deviation.Compatibility},
		{"decision", deviation.Decision},
		{"date", deviation.Date},
	} {
		if strings.TrimSpace(part.value) == "" {
			return refuse(CodeDeviationIncomplete, "the deviation of %s carries no %s", artifact.ID, part.name)
		}
	}
	if len(deviation.Artifacts) == 0 {
		return refuse(CodeDeviationIncomplete, "the deviation of %s names no artifact that moved with it", artifact.ID)
	}
	if deviation.PlannedVersion != artifact.PlannedVersion {
		return refuse(CodePlannedDrift, "the deviation of %s names the plan %s and the artifact carries %s", artifact.ID, deviation.PlannedVersion, artifact.PlannedVersion)
	}
	if deviation.Version != artifact.Version {
		return refuse(CodePlannedDrift, "the deviation of %s names the replacement %s and the artifact carries %s", artifact.ID, deviation.Version, artifact.Version)
	}
	named := false
	for _, id := range deviation.Artifacts {
		if id == artifact.ID {
			named = true
		}
	}
	if !named {
		return refuse(CodeDeviationIncomplete, "the deviation of %s does not name the artifact itself", artifact.ID)
	}

	date, err := time.Parse(deviationDateLayout, deviation.Date)
	if err != nil {
		return refuse(CodeDeviationDate, "the deviation of %s carries the date %q", artifact.ID, deviation.Date)
	}
	if date.After(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)) {
		return refuse(CodeDeviationDate, "the deviation of %s is dated %s and today is %s", artifact.ID, deviation.Date, today.Format(deviationDateLayout))
	}

	if check.ResolveDecision != nil {
		if err := check.ResolveDecision(deviation.Decision); err != nil {
			return refuse(CodeDeviationDecision, "the deviation of %s names the decision %q, which does not resolve: %v", artifact.ID, deviation.Decision, err)
		}
	}
	return nil
}

func (m Manifest) checkReleaseScheme() error {
	version := m.Distribution.Version
	match := releaseVersionPattern.FindStringSubmatch(version)
	if match == nil {
		return refuse(CodeReleaseScheme, "the distribution version %s is not 0.<n>.<patch> for feature release Rn", version)
	}
	revision := version + "-r" + match[1]
	if m.MediaRevision != revision {
		return refuse(CodeReleaseScheme, "the media revision %s does not match the distribution version %s, which reads %s", m.MediaRevision, version, revision)
	}
	for _, artifact := range m.Artifacts {
		if artifact.Kind != KindApplication {
			continue
		}
		if artifact.Version != version {
			return refuse(CodeReleaseScheme, "application %s carries %s and the distribution carries %s", artifact.ID, artifact.Version, version)
		}
	}
	return nil
}
