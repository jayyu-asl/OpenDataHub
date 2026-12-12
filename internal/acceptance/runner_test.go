package acceptance

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

func answeringHost() *stubHost {
	return hostAnswering(map[string]sshroute.Result{
		"cat /etc/os-release":         {Stdout: "PLATFORM_ID=\"platform:el9\"\n"},
		"uname -r":                    {Stdout: "5.14.0-427.el9.x86_64\n"},
		"cat /sys/fs/selinux/enforce": {Stdout: "1\n"},
		"getent passwd":               {Stdout: "root:x:0:0:root:/root:/bin/bash\n"},
		"systemctl list-unit-files --type=service --no-legend": {Stdout: "sshd.service enabled\n"},
		"rpm -qa --qf %{NAME}\\n":                              {Stdout: "bash\n"},
	})
}

func runnerOver(host HostTarget) *Runner {
	plan := Plan{
		ID:         "plan",
		Floor:      FloorEL9,
		Acceptance: true,
		Cases:      []Case{declaredCaseOf("CASE", PhaseInstall, "ODH-OPS-006")},
	}
	plan.Cases[0].Run = func(context.Context, HostTarget) error { return nil }

	return &Runner{
		Plan:     plan,
		Host:     host,
		Identity: Identity{Date: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), Sequence: 1, Driver: "operator"},
		Artifact: "the odh 2.0.0 build",
	}
}

func TestTheSubstrateTierComesFromTheTargetAndNeverFromTheCaller(t *testing.T) {
	outcome, err := runnerOver(answeringHost()).Run(context.Background())
	if err != nil {
		t.Fatalf("the run over a target that is not the guest = %v", err)
	}

	if outcome.Attestation.Tier != TierT0 {
		t.Fatalf("the target that is not the guest produced the %s tier, want %s: only the guest target is T1", outcome.Attestation.Tier, TierT0)
	}
	if !strings.Contains(outcome.Attestation.ArtifactAndRuntime, "the odh 2.0.0 build") || !strings.Contains(outcome.Attestation.ArtifactAndRuntime, "the el9 floor") {
		t.Fatalf("the attestation names the artifact and runtime %q, want the declared build and the floor the run observed", outcome.Attestation.ArtifactAndRuntime)
	}
}

func TestAContainerBackedRunCannotDeriveAnAcceptedRow(t *testing.T) {
	runner := runnerOver(answeringHost())
	outcome, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("the run = %v", err)
	}

	rows, err := Derive(runner.Plan, outcome)
	if err != nil {
		t.Fatalf("derive the rows of the run: %v", err)
	}
	if len(rows) != 1 || rows[0].SubstrateTier != TierT0 {
		t.Fatalf("the run derived %+v, want one row of the container tier", rows)
	}

	if err := ledgerAt(t, rows).Validate(); err == nil || !strings.Contains(err.Error(), "a self-check is never a ledger row") {
		t.Fatalf("the ledger holding the derived row = %v, want a refusal", err)
	}
}

func TestARunThatDeclaresNoArtifactIsRefused(t *testing.T) {
	runner := runnerOver(answeringHost())
	runner.Artifact = ""

	outcome, err := runner.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "declares no artifact") {
		t.Fatalf("the run that declares no artifact = %v, want a refusal", err)
	}
	if outcome.Attestation.Tier != "" {
		t.Fatalf("the refused run attested the %s tier", outcome.Attestation.Tier)
	}
}

func TestTheGuestTargetIsTheOnlyOneThatClaimsTheGuestTier(t *testing.T) {
	if TierOf(&Guest{}) != TierT1 {
		t.Fatalf("the guest target names the %s tier, want %s", TierOf(&Guest{}), TierT1)
	}
	if TierOf(answeringHost()) != TierT0 {
		t.Fatalf("a target that is not the guest names the %s tier, want %s", TierOf(answeringHost()), TierT0)
	}
	if TierOf(struct{ *Guest }{}) != TierT0 {
		t.Fatalf("a wrapper of the guest names the %s tier, want the wrapper's own", TierOf(struct{ *Guest }{}))
	}
}
