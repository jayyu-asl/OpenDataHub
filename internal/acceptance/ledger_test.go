package acceptance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ledgerAt(t *testing.T, body string, attestations ...Attestation) *Ledger {
	t.Helper()

	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "evidence-ledger.md"), []byte("# Evidence ledger\n\n"+body+"\n"), 0o644); err != nil {
		t.Fatalf("write the ledger: %v", err)
	}
	if len(attestations) != 0 {
		held := filepath.Join(directory, "attestations")
		if err := os.MkdirAll(held, 0o755); err != nil {
			t.Fatalf("create the attestation directory: %v", err)
		}
		for _, attestation := range attestations {
			body, err := json.Marshal(attestation)
			if err != nil {
				t.Fatalf("encode the attestation: %v", err)
			}
			name := strings.ReplaceAll(attestation.RunIdentity, "/", "-") + ".attestation.json"
			if err := os.WriteFile(filepath.Join(held, name), body, 0o644); err != nil {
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

func rowFor(state string, result string, tier string, gap string) Row {
	return Row{
		LedgerID:         "r1-ACCT-el9-2026-01-02-0001-operator",
		Case:             "ACCT",
		Requirements:     []string{"ODH-OPS-006", "ODH-OPS-007"},
		Scope:            "mandatory",
		Floor:            FloorEL9,
		SubstrateTier:    tier,
		FaultClass:       "none",
		RunIdentity:      "2026-01-02/1/operator",
		ActualResult:     result,
		State:            state,
		EvidenceLocation: "evidence/2026-01-02-0001-operator.attestation.json#sha256:abc",
		GapNote:          gap,
	}
}

func attested(run string, floor Floor, cases ...string) Attestation {
	return Attestation{
		RunIdentity: run,
		Plan:        "r1",
		Substrate:   "guest",
		Tier:        "T1",
		Floor:       floor,
		Kernel:      "5.14.0-427.el9.x86_64",
		SELinux:     "enforcing",
		Cases:       cases,
		StartedAt:   time.Date(2026, 1, 2, 8, 0, 0, 0, time.UTC),
	}
}

func TestAnExecutedRowIsValidEvidenceOnlyWithItsAttestation(t *testing.T) {
	ledger := ledgerAt(t, Render([]Row{rowFor(RowStateExecuted, "pass", "T1", None)}), attested("2026-01-02/1/operator", FloorEL9, "ACCT"))

	if err := ledger.Validate(); err != nil {
		t.Fatalf("the executed row with its attestation = %v, want valid evidence", err)
	}
	if held := ledger.Rows(); len(held) != 1 || held[0].Case != "ACCT" {
		t.Fatalf("the ledger carries %v, want the one row", held)
	}
}

func TestAnExecutedRowWithoutAnAttestationIsRefused(t *testing.T) {
	ledger := ledgerAt(t, Render([]Row{rowFor(RowStateExecuted, "pass", "T1", None)}))

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "carries no attestation") {
		t.Fatalf("the executed row without an attestation = %v, want a refusal", err)
	}
}

func TestAnExecutedRowNeverBorrowsAnotherFloor(t *testing.T) {
	ledger := ledgerAt(t, Render([]Row{rowFor(RowStateExecuted, "pass", "T1", None)}), attested("2026-01-02/1/operator", FloorEL8, "ACCT"))

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "backed by an attestation of the el8 floor") {
		t.Fatalf("the el9 row backed by an el8 attestation = %v, want a refusal", err)
	}
}

func TestAT0RecordIsNeverALedgerRow(t *testing.T) {
	ledger := ledgerAt(t, Render([]Row{rowFor(RowStateExecuted, "pass", "T0", None)}), attested("2026-01-02/1/operator", FloorEL9, "ACCT"))

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "a self-check is never a ledger row") {
		t.Fatalf("the T0 row = %v, want a refusal", err)
	}
}

func TestAPastedT0RecordIsRefused(t *testing.T) {
	ledger := ledgerAt(t, "## Rows\n\ntier: T0\n")

	err := ledger.Validate()
	if err == nil || !strings.Contains(err.Error(), "carries a T0 record") {
		t.Fatalf("the ledger with a pasted T0 record = %v, want a refusal", err)
	}
}

func TestARowThatNeverRanNamesItsGap(t *testing.T) {
	ledger := ledgerAt(t, Render([]Row{rowFor(RowStatePendingOwner, "not-run", "T1", None)}))
	if err := ledger.Validate(); err == nil || !strings.Contains(err.Error(), "names no gap") {
		t.Fatalf("the pending row without a gap = %v, want a refusal", err)
	}

	named := ledgerAt(t, Render([]Row{rowFor(RowStatePendingOwner, "not-run", "T1", "estate: the acceptance environment provider has not released a T1 guest")}))
	if err := named.Validate(); err != nil {
		t.Fatalf("the pending row with its gap = %v, want it valid", err)
	}
}

func TestTheRowsOfARunAreDerivedFromItsAttestation(t *testing.T) {
	directory := t.TempDir()
	plan := Plan{
		ID:    "plan",
		Floor: FloorEL9,
		Cases: []Case{
			{ID: "INSTALLED", Phase: PhaseInstall, Requirements: []string{"ODH-OPS-006"}, Creates: []string{"/opt/odh"}},
			{ID: "ESTATE", Phase: PhaseObserve, Requirements: []string{"ODH-ACC-001"}, GapNote: "estate: the provider has not released a guest"},
		},
	}
	outcome := Outcome{
		Attestation: Attestation{RunIdentity: "2026-01-02/1/operator", Tier: "T1", Floor: FloorEL9, Cases: []string{"INSTALLED"}},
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

	rows := Derive(plan, outcome)
	if len(rows) != 2 {
		t.Fatalf("the run derived %v, want one row per case", rows)
	}
	executed, waiting := rows[0], rows[1]
	if executed.State != RowStateExecuted || executed.ActualResult != "pass" {
		t.Fatalf("the executed row = %+v", executed)
	}
	if !strings.HasPrefix(executed.EvidenceLocation, outcome.Location+"#sha256:") {
		t.Fatalf("the executed row's evidence = %q, want the attestation and its digest", executed.EvidenceLocation)
	}
	if waiting.State != RowStatePendingOwner || waiting.GapNote != "estate: the provider has not released a guest" {
		t.Fatalf("the unrun row = %+v, want the case's own gap", waiting)
	}
	if executed.Requirements[0] != "ODH-OPS-006" || executed.LedgerID == waiting.LedgerID {
		t.Fatalf("the derived rows = %+v, want the case's requirements and a stable row each", rows)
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
