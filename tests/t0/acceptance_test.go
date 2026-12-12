package t0_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/acceptance"
	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
)

const (
	acceptancePlanID      = "t0-host-target"
	acceptancePlanAccount = "odh-plan"
	acceptancePlanRoot    = "/opt/odh-plan"
	acceptancePlanFile    = acceptancePlanRoot + "/installed"
	acceptancePlanResidue = acceptancePlanRoot + "/killed-run"
)

func acceptanceFloor(t *testing.T) acceptance.Floor {
	t.Helper()

	floor, err := containertest.FloorFromEnv()
	if err != nil {
		t.Fatalf("the acceptance plan cannot say which floor it proves: %v", err)
	}
	return floor
}

func otherAcceptanceFloor(floor acceptance.Floor) acceptance.Floor {
	if floor == acceptance.FloorEL8 {
		return acceptance.FloorEL9
	}
	return acceptance.FloorEL8
}

func createTheAccount(ctx context.Context, target acceptance.HostTarget) error {
	if target.AccountOf(acceptancePlanAccount) != "" {
		return nil
	}
	result, err := target.Exec(ctx, "root", nil, []string{"useradd", "--system", "--shell", "/sbin/nologin", acceptancePlanAccount})
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("useradd exited %d: %s", result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	return nil
}

func hostPlan(floor acceptance.Floor) acceptance.Plan {
	declared := func(id string, phase acceptance.Phase, requirements ...string) acceptance.Case {
		return acceptance.Case{
			ID:                   id,
			Phase:                phase,
			Requirements:         requirements,
			SourceDecision:       "Spec #176",
			Scope:                "mandatory",
			PathAndConfiguration: "the container target behind the same host interface a guest answers",
			Topology:             "one container on the floor the run names",
			FaultClass:           "none",
			Fixture:              "the plan's own account and file",
			ExpectedResult:       "the case reaches its declared end state on the target it addressed",
			NumericGate:          "none",
			OwnerRole:            "the implementation owner",
			TechnicalApproval:    "the implementation owner",
		}
	}

	install := declared("T0-INSTALL", acceptance.PhaseInstall, "ODH-OPS-006")
	install.Creates = []string{acceptancePlanRoot}
	install.Run = func(ctx context.Context, target acceptance.HostTarget) error {
		if err := createTheAccount(ctx, target); err != nil {
			return err
		}
		target.InstallFile("plan-file", acceptancePlanFile, []byte("installed\n"), "0644")
		return nil
	}

	observe := declared("T0-OBSERVE", acceptance.PhaseObserve, "ODH-OPS-007")
	observe.Run = func(ctx context.Context, target acceptance.HostTarget) error {
		if target.AccountOf(acceptancePlanAccount) == "" {
			return fmt.Errorf("the account %s is absent", acceptancePlanAccount)
		}
		result, err := target.Exec(ctx, "root", nil, []string{"cat", acceptancePlanFile})
		if err != nil {
			return err
		}
		if result.ExitCode != 0 || result.Stdout != "installed\n" {
			return fmt.Errorf("the installed file reads %q at exit %d", result.Stdout, result.ExitCode)
		}
		return nil
	}

	upgrade := declared("T0-UPGRADE", acceptance.PhaseUpgrade, "ODH-OPS-007")
	upgrade.Run = func(ctx context.Context, target acceptance.HostTarget) error {
		target.InstallFile("plan-file", acceptancePlanFile, []byte("installed\n"), "0644")
		return nil
	}

	recover := declared("T0-RECOVER", acceptance.PhaseRecover, "ODH-OPS-007")
	recover.Run = func(ctx context.Context, target acceptance.HostTarget) error {
		result, err := target.Exec(ctx, "root", nil, []string{"stat", "-c", "%n", acceptancePlanResidue})
		if err != nil {
			return err
		}
		if result.ExitCode == 0 {
			return fmt.Errorf("the artifact of the killed run %s is still present", acceptancePlanResidue)
		}
		return nil
	}

	estate := declared("T0-ESTATE", acceptance.PhaseObserve, "ODH-ACC-001")
	estate.GapNote = "estate: the acceptance environment provider has not released a T1 guest, so no guest run has executed"

	return acceptance.Plan{
		ID:         acceptancePlanID,
		Floor:      floor,
		Acceptance: true,
		Cases:      []acceptance.Case{install, observe, upgrade, recover, estate},
		EndState: acceptance.EndState{
			Accounts: []string{acceptancePlanAccount},
			Paths: []acceptance.PathState{
				{Path: acceptancePlanFile, Owner: "root", Group: "root", Mode: "644"},
			},
		},
	}
}

func acceptanceRunner(t *testing.T, floor acceptance.Floor, observed *recordedHost, sequence int) *acceptance.Runner {
	t.Helper()

	return &acceptance.Runner{
		Plan:      hostPlan(floor),
		Host:      observed,
		Identity:  acceptance.Identity{Date: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), Sequence: sequence, Driver: "self-check"},
		Substrate: "a container on a development machine or CI, behind the same host target as a guest",
		Artifact:  "the odh build of this worktree",
		NotProven: "no admitted operating system: the container's users, units and sudo build are not an admitted EL8 or EL9 host's, and no guest run has executed",
		Directory: t.TempDir(),
	}
}

func acceptanceContainer(t *testing.T) *recordedHost {
	t.Helper()

	return record(t, "root", startContainer(t, containertest.Base(t), "root", verifyNetwork))
}

func TestTheAcceptancePlanRunsItsPhasesAndReachesItsEndState(t *testing.T) {
	observed := acceptanceContainer(t)
	runner := acceptanceRunner(t, acceptanceFloor(t), observed, 1)

	outcome, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("the acceptance plan = %v", err)
	}

	want := []string{"T0-INSTALL", "T0-OBSERVE", "T0-ESTATE", "T0-UPGRADE", "T0-RECOVER"}
	held := []string{}
	for _, run := range outcome.Record.Cases {
		held = append(held, run.Case)
	}
	if strings.Join(held, ",") != strings.Join(want, ",") {
		t.Fatalf("the plan ran %v, want the four phases in order followed by the declared but unexecuted case", held)
	}
	for _, run := range outcome.Record.Cases {
		if run.Case == "T0-ESTATE" {
			if run.ActualResult != "not-run" || !strings.Contains(run.Note, "estate") {
				t.Fatalf("the unexecuted case = %+v, want it recorded as not run with its gap", run)
			}
		} else if run.ActualResult != "pass" {
			t.Fatalf("the case %s = %+v, want it passed", run.Case, run)
		}
	}
	if held := observed.AccountOf(acceptancePlanAccount); held == "" {
		t.Fatalf("the plan completed without creating %s", acceptancePlanAccount)
	}
	if held := stateOf(t, observed, acceptancePlanFile); held != "root:root:644" {
		t.Fatalf("the declared end state of %s is %q", acceptancePlanFile, held)
	}
	if outcome.Location == "" {
		t.Fatal("the run wrote no attestation")
	}
	if _, err := os.Stat(outcome.Location); err != nil {
		t.Fatalf("the attestation of the run: %v", err)
	}
	if _, err := os.Stat(strings.Replace(outcome.Location, ".attestation.json", ".record.json", 1)); err != nil {
		t.Fatalf("the record of the run: %v", err)
	}
}

func TestTheAttestationOfARunCarriesTheHostStateItRanOn(t *testing.T) {
	observed := acceptanceContainer(t)
	runner := acceptanceRunner(t, acceptanceFloor(t), observed, 1)

	outcome, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("the acceptance plan = %v", err)
	}

	body, err := os.ReadFile(outcome.Location)
	if err != nil {
		t.Fatalf("read the attestation: %v", err)
	}
	var attestation acceptance.Attestation
	if err := json.Unmarshal(body, &attestation); err != nil {
		t.Fatalf("decode the attestation: %v", err)
	}
	if attestation.Floor != acceptanceFloor(t) || attestation.Kernel == "" || attestation.SELinux == "" {
		t.Fatalf("the attestation names the floor %q, kernel %q and SELinux %q", attestation.Floor, attestation.Kernel, attestation.SELinux)
	}
	if len(attestation.Accounts) == 0 || len(attestation.Packages) == 0 {
		t.Fatalf("the attestation carries %d accounts and %d packages, want the host's own facts", len(attestation.Accounts), len(attestation.Packages))
	}
	if attestation.RunIdentity != "2026-01-02/1/self-check" {
		t.Fatalf("the attestation names the run %q", attestation.RunIdentity)
	}
	if attestation.Tier != "T0" || !strings.Contains(attestation.Substrate, "container") {
		t.Fatalf("the attestation names the substrate %q at the %s tier, want the container named and T0", attestation.Substrate, attestation.Tier)
	}
	if !strings.Contains(attestation.ArtifactAndRuntime, "the odh build of this worktree") || !strings.Contains(attestation.ArtifactAndRuntime, "the "+string(acceptanceFloor(t))+" floor") {
		t.Fatalf("the attestation names the artifact and runtime %q, want the declared build and the floor the run observed", attestation.ArtifactAndRuntime)
	}
	if !strings.Contains(attestation.NotProven, "no guest run has executed") {
		t.Fatalf("the attestation does not say what it does not prove: %q", attestation.NotProven)
	}
	for _, ran := range []string{"T0-INSTALL", "T0-OBSERVE", "T0-UPGRADE", "T0-RECOVER"} {
		if !strings.Contains(strings.Join(attestation.Cases, ","), ran) {
			t.Fatalf("the attestation does not carry the case %s: %v", ran, attestation.Cases)
		}
	}
}

func TestTheContainerRunsDerivedRowsAreNeverLedgerRows(t *testing.T) {
	observed := acceptanceContainer(t)
	runner := acceptanceRunner(t, acceptanceFloor(t), observed, 1)

	outcome, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("the acceptance plan = %v", err)
	}
	rows, err := acceptance.Derive(runner.Plan, outcome)
	if err != nil {
		t.Fatalf("derive the rows of the run: %v", err)
	}
	if len(rows) != 5 {
		t.Fatalf("the run derived %d rows, want one per requirement of each case it ran", len(rows))
	}
	for _, row := range rows {
		if row.SubstrateTier != "T0" {
			t.Fatalf("the row %s names the tier %q, want the container run's T0", row.LedgerID, row.SubstrateTier)
		}
	}

	directory := t.TempDir()
	body, err := os.ReadFile(outcome.Location)
	if err != nil {
		t.Fatalf("read the attestation: %v", err)
	}
	attestations := filepath.Join(directory, "attestations")
	if err := os.MkdirAll(attestations, 0o755); err != nil {
		t.Fatalf("create the attestation directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(attestations, filepath.Base(outcome.Location)), body, 0o644); err != nil {
		t.Fatalf("place the attestation: %v", err)
	}
	seed := "# Ledger seed\n\n| Seed id | Case | Requirements | Scope | First gate | Blocker |\n| --- | --- | --- | --- | --- | --- |\n| SEED-01 | T0-INSTALL | ODH-OPS-006 | mandatory | R1 | estate |\n| SEED-02 | T0-OBSERVE | ODH-OPS-007 | mandatory | R1 | estate |\n"
	if err := os.WriteFile(filepath.Join(directory, "ledger-seed.md"), []byte(seed), 0o644); err != nil {
		t.Fatalf("write the ledger seed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "evidence-ledger.md"), []byte("# Evidence ledger\n\n"+acceptance.Render(rows)+"\n"), 0o644); err != nil {
		t.Fatalf("write the ledger: %v", err)
	}
	ledger, err := acceptance.LoadLedger(directory)
	if err != nil {
		t.Fatalf("load the ledger: %v", err)
	}
	if err := ledger.Validate(); err == nil || !strings.Contains(err.Error(), "T0") {
		t.Fatalf("the ledger with a container run's rows = %v, want a refusal", err)
	}
}

func TestTheAcceptancePlanRefusesAFloorItWasNotDeclaredFor(t *testing.T) {
	observed := acceptanceContainer(t)
	runner := acceptanceRunner(t, otherAcceptanceFloor(acceptanceFloor(t)), observed, 1)

	if _, err := runner.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "floor") {
		t.Fatalf("the plan declared for the other floor = %v, want a floor refusal", err)
	}
	for _, command := range observed.commands() {
		if strings.HasPrefix(command, "useradd") || strings.HasPrefix(command, "install") {
			t.Fatalf("the refused plan changed the host: %q", command)
		}
	}
}

func TestTheAcceptancePlanReclaimsAKilledRunsArtifacts(t *testing.T) {
	observed := acceptanceContainer(t)
	runner := acceptanceRunner(t, acceptanceFloor(t), observed, 1)

	if _, _, code := rootOf(t, observed, "install", "-d", "-m", "0755", acceptancePlanRoot); code != 0 {
		t.Fatalf("stage the residue of the killed run: %d", code)
	}
	if _, _, code := rootOf(t, observed, "install", "-m", "0644", "/etc/hostname", acceptancePlanResidue); code != 0 {
		t.Fatalf("stage the residue of the killed run: %d", code)
	}

	if _, err := runner.Run(context.Background()); err != nil {
		t.Fatalf("the acceptance plan over a killed run's residue = %v", err)
	}

	reclaimed := -1
	installed := -1
	for index, command := range observed.commands() {
		if reclaimed < 0 && strings.HasPrefix(command, "rm -rf ") && strings.Contains(command, acceptancePlanRoot) {
			reclaimed = index
		}
		if installed < 0 && strings.Contains(command, acceptancePlanFile) && strings.HasPrefix(command, "install -m") {
			installed = index
		}
	}
	if reclaimed < 0 {
		t.Fatalf("the plan never reclaimed its own artifacts by name: %v", observed.commands())
	}
	if installed >= 0 && installed < reclaimed {
		t.Fatalf("the plan installed its file before reclaiming the killed run's artifacts: %v", observed.commands())
	}
	if present(t, observed, acceptancePlanResidue) {
		t.Fatalf("the residue of the killed run %s survived the reclaim", acceptancePlanResidue)
	}
}

func TestTheAcceptancePlanIsIdempotent(t *testing.T) {
	observed := acceptanceContainer(t)

	first, err := acceptanceRunner(t, acceptanceFloor(t), observed, 1).Run(context.Background())
	if err != nil {
		t.Fatalf("the first run = %v", err)
	}
	second, err := acceptanceRunner(t, acceptanceFloor(t), observed, 2).Run(context.Background())
	if err != nil {
		t.Fatalf("the second run on the same host = %v", err)
	}

	if !reflect.DeepEqual(first.Record.After.Accounts, second.Record.Before.Accounts) {
		t.Fatalf("the second run started from %d accounts, want the first run's end state of %d", len(second.Record.Before.Accounts), len(first.Record.After.Accounts))
	}
	if !reflect.DeepEqual(first.Record.After.Packages, second.Record.Before.Packages) {
		t.Fatalf("the second run started from %d packages, want the first run's end state of %d", len(second.Record.Before.Packages), len(first.Record.After.Packages))
	}
	if first.Record.RunIdentity == second.Record.RunIdentity {
		t.Fatalf("the two runs carry the same identity %q, so one would overwrite the other", first.Record.RunIdentity)
	}
	if stateOf(t, observed, acceptancePlanFile) != "root:root:644" {
		t.Fatalf("the end state after the second run is %q", stateOf(t, observed, acceptancePlanFile))
	}
}
