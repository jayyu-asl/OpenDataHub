package acceptance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const ledgerSeedCase = `# Ledger seed

| Seed id | Case | Requirements | Scope | First gate | Blocker |
| --- | --- | --- | --- | --- | --- |
| SEED-01 | ACCT (EL9) | ODH-OPS-006, ODH-OPS-007 | mandatory | R1 | estate |
| SEED-02 | INSTALLED | ODH-OPS-006 | mandatory | R1 | estate |
`

func ledgerAt(t *testing.T, rows []Row, attestations ...Attestation) *Ledger {
	t.Helper()

	return ledgerAtWithSeed(t, ledgerSeedCase, rows, attestations...)
}

func ledgerAtWithSeed(t *testing.T, seed string, rows []Row, attestations ...Attestation) *Ledger {
	t.Helper()

	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "ledger-seed.md"), []byte(seed), 0o644); err != nil {
		t.Fatalf("write the ledger seed: %v", err)
	}
	body := "# Evidence ledger\n\n" + Render(rows) + "\n"
	if err := os.WriteFile(filepath.Join(directory, "evidence-ledger.md"), []byte(body), 0o644); err != nil {
		t.Fatalf("write the ledger: %v", err)
	}
	if len(attestations) != 0 {
		carried := filepath.Join(directory, "attestations")
		if err := os.MkdirAll(carried, 0o755); err != nil {
			t.Fatalf("create the attestation directory: %v", err)
		}
		for _, attestation := range attestations {
			body, err := json.Marshal(attestation)
			if err != nil {
				t.Fatalf("encode the attestation: %v", err)
			}
			name := strings.ReplaceAll(attestation.RunIdentity, "/", "-") + ".attestation.json"
			if err := os.WriteFile(filepath.Join(carried, name), body, 0o644); err != nil {
				t.Fatalf("write the attestation: %v", err)
			}
		}
	}
	ledger, err := LoadLedger(directory)
	if err != nil {
		t.Fatalf("load the ledger: %v", err)
	}
	return ledger
}

func evidenceAt(t *testing.T, directory string, body string) (string, string) {
	t.Helper()

	path := filepath.Join(directory, "evidence", "2026-01-02-0001-operator.attestation.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create the evidence directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write the evidence: %v", err)
	}
	sum := sha256.Sum256([]byte(body))
	return path, hex.EncodeToString(sum[:])
}

func declaredCaseOf(id string, phase Phase, requirements ...string) Case {
	return Case{
		ID:                   id,
		Phase:                phase,
		Requirements:         requirements,
		SourceDecision:       "Spec #176",
		Scope:                "mandatory",
		PathAndConfiguration: "the host contract",
		Topology:             "one guest",
		FaultClass:           "none",
		Fixture:              "none",
		ExpectedResult:       "the case's declared end state is reached",
		NumericGate:          "none",
		OwnerRole:            "acceptance",
		TechnicalApproval:    "technical owner",
	}
}

func rowFor(t *testing.T, state string, result string, tier string, gap string) Row {
	t.Helper()

	path, digest := evidenceAt(t, t.TempDir(), `{"run_identity":"2026-01-02/1/operator"}`)
	return Row{
		LedgerID:             "r1-ACCT-ODH-OPS-006-el9-2026-01-02-0001-operator",
		Requirement:          "ODH-OPS-006",
		SourceDecision:       "Spec #176",
		Case:                 "ACCT",
		Scope:                "mandatory",
		Floor:                FloorEL9,
		PathAndConfiguration: "the account and mount declarations of the host",
		ArtifactAndRuntime:   "the odh 2.0.0 build, the el9 floor, kernel 5.14.0-427.el9.x86_64",
		Topology:             "one guest",
		SubstrateTier:        tier,
		FaultClass:           "none",
		Fixture:              "none",
		ExpectedResult:       "the declared accounts and mounts are present and reported",
		NumericGate:          "none",
		ActualResult:         result,
		RunIdentity:          "2026-01-02/1/operator",
		EvidenceLocation:     path + "#sha256:" + digest,
		OwnerRole:            "acceptance",
		TechnicalApproval:    "technical owner",
		State:                state,
		GapNote:              gap,
	}
}

func attested(run string, floor Floor, cases ...string) Attestation {
	return Attestation{
		RunIdentity:        run,
		Plan:               "r1",
		Substrate:          "guest",
		Tier:               "T1",
		Floor:              floor,
		Kernel:             "5.14.0-427.el9.x86_64",
		SELinux:            "enforcing",
		ArtifactAndRuntime: "the odh 2.0.0 build, the el9 floor, kernel 5.14.0-427.el9.x86_64",
		Cases:              cases,
		StartedAt:          time.Date(2026, 1, 2, 8, 0, 0, 0, time.UTC),
	}
}

func TestAnExecutedRowIsValidEvidenceOnlyWithItsAttestation(t *testing.T) {
	ledger := ledgerAt(t, []Row{rowFor(t, RowStateExecuted, "pass", "T1", None)}, attested("2026-01-02/1/operator", FloorEL9, "ACCT"))

	if err := ledger.Validate(); err != nil {
		t.Fatalf("the executed row with its attestation = %v, want valid evidence", err)
	}
	if carried := ledger.Rows(); len(carried) != 1 || carried[0].Case != "ACCT" {
		t.Fatalf("the ledger carries %v, want the one row", carried)
	}
}

func TestAnExecutedRowWithoutAnAttestationIsRefused(t *testing.T) {
	ledger := ledgerAt(t, []Row{rowFor(t, RowStateExecuted, "pass", "T1", None)})

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "carries no attestation") {
		t.Fatalf("the executed row without an attestation = %v, want a refusal", err)
	}
}

func TestAnExecutedRowNeverBorrowsAnotherFloor(t *testing.T) {
	ledger := ledgerAt(t, []Row{rowFor(t, RowStateExecuted, "pass", "T1", None)}, attested("2026-01-02/1/operator", FloorEL8, "ACCT"))

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "backed by an attestation of the el8 floor") {
		t.Fatalf("the el9 row backed by an el8 attestation = %v, want a refusal", err)
	}
}

func TestAT0RecordIsNeverALedgerRow(t *testing.T) {
	ledger := ledgerAt(t, []Row{rowFor(t, RowStateExecuted, "pass", "T0", None)}, attested("2026-01-02/1/operator", FloorEL9, "ACCT"))

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "a self-check is never a ledger row") {
		t.Fatalf("the T0 row = %v, want a refusal", err)
	}
}

func TestAPastedT0RecordIsRefused(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "ledger-seed.md"), []byte(ledgerSeedCase), 0o644); err != nil {
		t.Fatalf("write the ledger seed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "evidence-ledger.md"), []byte("# Evidence ledger\n\n## Rows\n\ntier: T0\n"), 0o644); err != nil {
		t.Fatalf("write the ledger: %v", err)
	}
	ledger, err := LoadLedger(directory)
	if err != nil {
		t.Fatalf("load the ledger: %v", err)
	}

	if err := ledger.Validate(); err == nil || !strings.Contains(err.Error(), "carries a T0 record") {
		t.Fatalf("the ledger with a pasted T0 record = %v, want a refusal", err)
	}
}

func TestARowThatNeverRanNamesItsGap(t *testing.T) {
	ledger := ledgerAt(t, []Row{rowFor(t, RowStatePendingOwner, "not-run", "T1", None)})
	if err := ledger.Validate(); err == nil || !strings.Contains(err.Error(), "names no gap") {
		t.Fatalf("the pending row without a gap = %v, want a refusal", err)
	}

	named := ledgerAt(t, []Row{rowFor(t, RowStatePendingOwner, "not-run", "T1", "estate: the acceptance environment provider has not released a T1 guest")})
	if err := named.Validate(); err != nil {
		t.Fatalf("the pending row with its gap = %v, want it valid", err)
	}
}

func TestARowWhoseCaseIsNotSeededIsRefused(t *testing.T) {
	row := rowFor(t, RowStatePendingOwner, "not-run", "T1", "estate: the acceptance environment provider has not released a T1 guest")
	row.Case = "HOST-LISTS"

	ledger := ledgerAt(t, []Row{row})

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "which the ledger seed does not carry") {
		t.Fatalf("the row of an unseeded case = %v, want a refusal", err)
	}
}

func TestTheSeedTellsOneFloorFromAnother(t *testing.T) {
	const seed = `# Ledger seed

| Seed id | Case | Requirements | Scope | First gate | Blocker |
| --- | --- | --- | --- | --- | --- |
| SEED-01 | DELIV-OFF (EL9) | ODH-DIST-001 | mandatory | R1 | estate |
`
	gap := "estate: the acceptance environment provider has not released a T1 guest"
	onNine := rowFor(t, RowStatePendingOwner, "not-run", "T1", gap)
	onNine.Case = "DELIV-OFF"
	onNine.Requirement = "ODH-DIST-001"
	onNine.Floor = FloorEL9
	onNine.LedgerID = "r1-DELIV-OFF-ODH-DIST-001-el9-2026-01-02-0001-operator"
	if err := ledgerAtWithSeed(t, seed, []Row{onNine}).Validate(); err != nil {
		t.Fatalf("the seeded row on its own floor = %v, want valid evidence", err)
	}

	onEight := onNine
	onEight.Floor = FloorEL8
	onEight.LedgerID = "r1-DELIV-OFF-ODH-DIST-001-el8-2026-01-02-0001-operator"
	if err := ledgerAtWithSeed(t, seed, []Row{onEight}).Validate(); err == nil || !strings.Contains(err.Error(), "which the ledger seed does not carry") {
		t.Fatalf("the row on the floor the seed does not carry = %v, want a refusal", err)
	}
}

func TestALedgerWithoutItsSeedIsRefused(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "evidence-ledger.md"), []byte("# Evidence ledger\n\n"+Render(nil)+"\n"), 0o644); err != nil {
		t.Fatalf("write the ledger: %v", err)
	}

	if _, err := LoadLedger(directory); err == nil || !strings.Contains(err.Error(), "without its seed") {
		t.Fatalf("the ledger with no seed = %v, want a refusal", err)
	}
}

func TestARewrittenArtifactCannotInheritAnOldResult(t *testing.T) {
	row := rowFor(t, RowStateExecuted, "pass", "T1", None)
	location, _, _ := strings.Cut(row.EvidenceLocation, "#sha256:")
	if err := os.WriteFile(location, []byte(`{"run_identity":"2026-01-02/1/operator","result":"rewritten"}`), 0o644); err != nil {
		t.Fatalf("rewrite the evidence: %v", err)
	}

	ledger := ledgerAt(t, []Row{row}, attested("2026-01-02/1/operator", FloorEL9, "ACCT"))

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "not the") || !strings.Contains(err.Error(), "its digest names") {
		t.Fatalf("the row whose evidence was rewritten = %v, want a refusal", err)
	}
}

func TestAnExecutedRowWithoutADigestIsRefused(t *testing.T) {
	row := rowFor(t, RowStateExecuted, "pass", "T1", None)
	row.EvidenceLocation, _, _ = strings.Cut(row.EvidenceLocation, "#sha256:")

	ledger := ledgerAt(t, []Row{row}, attested("2026-01-02/1/operator", FloorEL9, "ACCT"))

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "without its digest") {
		t.Fatalf("the row without a digest = %v, want a refusal", err)
	}
}

func TestTheRowsOfARunAreDerivedPerRequirementOfACase(t *testing.T) {
	directory := t.TempDir()
	plan := Plan{
		ID:         "plan",
		Floor:      FloorEL9,
		Acceptance: true,
		Cases: []Case{
			func() Case {
				declared := declaredCaseOf("INSTALLED", PhaseInstall, "ODH-OPS-006", "ODH-OPS-007")
				declared.Creates = []string{"/opt/odh"}
				return declared
			}(),
			func() Case {
				declared := declaredCaseOf("ESTATE", PhaseObserve, "ODH-ACC-001")
				declared.GapNote = "estate: the provider has not released a guest"
				return declared
			}(),
		},
	}
	outcome := Outcome{
		Attestation: attested("2026-01-02/1/operator", FloorEL9, "INSTALLED"),
		Record: Record{
			RunIdentity: "2026-01-02/1/operator",
			Plan:        "plan",
			Floor:       FloorEL9,
			Cases: []CaseOutcome{
				{Case: "INSTALLED", Phase: PhaseInstall, ActualResult: "pass"},
				{Case: "ESTATE", Phase: PhaseObserve, ActualResult: "not-run"},
			},
		},
		Location: filepath.Join(directory, "2026-01-02-0001-operator.attestation.json"),
	}
	if err := os.WriteFile(outcome.Location, []byte(`{"run_identity":"2026-01-02/1/operator"}`), 0o644); err != nil {
		t.Fatalf("write the attestation: %v", err)
	}

	rows, err := Derive(plan, outcome)
	if err != nil {
		t.Fatalf("derive the rows of the run: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("the run derived %v, want one row per requirement of each case", rows)
	}
	executed, waiting := rows[:2], rows[2]
	for _, row := range executed {
		if row.State != RowStateExecuted || row.ActualResult != "pass" {
			t.Fatalf("the executed row = %+v", row)
		}
		if !strings.HasPrefix(row.EvidenceLocation, outcome.Location+"#sha256:") {
			t.Fatalf("the executed row's evidence = %q, want the attestation and its digest", row.EvidenceLocation)
		}
		if row.ArtifactAndRuntime != outcome.Attestation.ArtifactAndRuntime {
			t.Fatalf("the executed row's artifact = %q, want the attestation's", row.ArtifactAndRuntime)
		}
	}
	if executed[0].Requirement != "ODH-OPS-006" || executed[1].Requirement != "ODH-OPS-007" {
		t.Fatalf("the executed rows carry %q and %q, want one requirement each", executed[0].Requirement, executed[1].Requirement)
	}
	if executed[0].LedgerID == executed[1].LedgerID {
		t.Fatalf("the two requirements of one case share the ledger id %q", executed[0].LedgerID)
	}
	if waiting.State != RowStatePendingOwner || waiting.GapNote != "estate: the provider has not released a guest" {
		t.Fatalf("the unrun row = %+v, want the case's own gap", waiting)
	}
}

func TestAPlanThatDoesNotDeclareItsRowIsRefused(t *testing.T) {
	plan := Plan{
		ID:         "plan",
		Floor:      FloorEL9,
		Acceptance: true,
		Cases: []Case{
			func() Case {
				declared := declaredCaseOf("INSTALLED", PhaseInstall, "ODH-OPS-006")
				declared.SourceDecision = ""
				return declared
			}(),
		},
	}
	outcome := Outcome{
		Attestation: attested("2026-01-02/1/operator", FloorEL9, "INSTALLED"),
		Record: Record{
			RunIdentity: "2026-01-02/1/operator",
			Plan:        "plan",
			Floor:       FloorEL9,
			Cases:       []CaseOutcome{{Case: "INSTALLED", Phase: PhaseInstall, ActualResult: "pass"}},
		},
	}

	if _, err := Derive(plan, outcome); err == nil || !strings.Contains(err.Error(), "without its source_decision") {
		t.Fatalf("the plan whose case declares no source decision = %v, want a refusal", err)
	}
}

func TestASubstrateContractPlanDerivesNoLedgerRow(t *testing.T) {
	plan := Plan{ID: "host-contract", Floor: FloorEL9, Cases: []Case{{ID: "HOST-LISTS", Phase: PhaseInstall, Requirements: []string{"ODH-OPS-004"}}}}
	outcome := Outcome{
		Attestation: attested("2026-01-02/1/operator", FloorEL9, "HOST-LISTS"),
		Record: Record{
			RunIdentity: "2026-01-02/1/operator",
			Floor:       FloorEL9,
			Cases:       []CaseOutcome{{Case: "HOST-LISTS", Phase: PhaseInstall, ActualResult: "pass"}},
		},
	}

	if _, err := Derive(plan, outcome); err == nil || !strings.Contains(err.Error(), "derives no ledger row") {
		t.Fatalf("the substrate contract plan = %v, want it to derive no row", err)
	}
}

func TestACaseThatCannotRunWithoutItsGapIsRefused(t *testing.T) {
	plan := Plan{
		ID:         "plan",
		Floor:      FloorEL9,
		Acceptance: true,
		Cases:      []Case{declaredCaseOf("ESTATE", PhaseObserve, "ODH-ACC-001")},
	}
	outcome := Outcome{
		Attestation: attested("2026-01-02/1/operator", FloorEL9),
		Record: Record{
			RunIdentity: "2026-01-02/1/operator",
			Plan:        "plan",
			Floor:       FloorEL9,
			Cases:       []CaseOutcome{{Case: "ESTATE", Phase: PhaseObserve, ActualResult: "not-run"}},
		},
	}

	if _, err := Derive(plan, outcome); err == nil || !strings.Contains(err.Error(), "without its gap_note") {
		t.Fatalf("the case declared not run with no gap = %v, want a refusal", err)
	}
}

func TestTheFrozenFieldTableAndTheMachineTableDescribeOneRow(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", "docs", "r1", "acceptance", "evidence-ledger.md"))
	if err != nil {
		t.Fatalf("read the evidence ledger: %v", err)
	}

	frozen := []string{}
	found, header := false, false
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "## Row fields" {
			found = true
			continue
		}
		if !found {
			continue
		}
		if !strings.HasPrefix(trimmed, "|") {
			if header {
				break
			}
			continue
		}
		cells := cellsOf(trimmed)
		if !header {
			header = true
			continue
		}
		if isSeparator(cells) {
			continue
		}
		frozen = append(frozen, strings.Trim(cells[0], "`"))
	}
	if len(frozen) == 0 {
		t.Fatal("the evidence ledger carries no frozen field table")
	}
	if strings.Join(frozen, ",") != strings.Join(rowColumns(), ",") {
		t.Fatalf("the frozen field table names %v, want the machine table's %v", frozen, rowColumns())
	}
}

func TestTheRepositoryLedgerIsValid(t *testing.T) {
	ledger, err := LoadLedger(filepath.Join("..", "..", "docs", "r1", "acceptance"))
	if err != nil {
		t.Fatalf("load the repository's evidence ledger: %v", err)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("the repository's evidence ledger = %v", err)
	}
	for _, row := range ledger.Rows() {
		if row.State == RowStateExecuted {
			t.Fatalf("the repository holds an executed row %q, and no guest run has executed yet", row.LedgerID)
		}
	}
}
