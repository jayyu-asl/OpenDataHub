package acceptance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	RowStateExecuted     = "executed"
	RowStatePendingOwner = "pending-owner"
	RowStateNoCarrier    = "no-carrier"

	None = "none"
)

type Row struct {
	LedgerID         string
	Case             string
	Requirements     []string
	Scope            string
	Floor            Floor
	SubstrateTier    string
	FaultClass       string
	RunIdentity      string
	ActualResult     string
	State            string
	EvidenceLocation string
	GapNote          string
}

func Derive(plan Plan, outcome Outcome) []Row {
	cases := map[string]Case{}
	for _, declared := range plan.Cases {
		cases[declared.ID] = declared
	}
	digest := ""
	if outcome.Location != "" {
		digest = digestOf(outcome.Location)
	}
	rows := make([]Row, 0, len(outcome.Record.Cases))
	for _, held := range outcome.Record.Cases {
		declared, known := cases[held.Case]
		if !known {
			continue
		}
		state := RowStateExecuted
		gap := None
		if held.ActualResult == "not-run" {
			state = RowStatePendingOwner
			gap = declared.GapNote
			if gap == "" {
				gap = None
			}
		} else if held.ActualResult != "pass" {
			gap = held.Note
		}
		evidence := None
		if state == RowStateExecuted {
			evidence = outcome.Location
			if digest != "" {
				evidence += "#sha256:" + digest
			}
		}
		rows = append(rows, Row{
			LedgerID:         ledgerID(plan, held.Case, outcome),
			Case:             held.Case,
			Requirements:     declared.Requirements,
			Scope:            scopeOf(declared),
			Floor:            outcome.Record.Floor,
			SubstrateTier:    outcome.Attestation.Tier,
			FaultClass:       faultOf(declared),
			RunIdentity:      outcome.Record.RunIdentity,
			ActualResult:     held.ActualResult,
			State:            state,
			EvidenceLocation: evidence,
			GapNote:          gap,
		})
	}
	return rows
}

func ledgerID(plan Plan, caseID string, outcome Outcome) string {
	return strings.Join([]string{plan.ID, caseID, string(outcome.Record.Floor), strings.ReplaceAll(outcome.Record.RunIdentity, "/", "-")}, "-")
}

func scopeOf(declared Case) string {
	if declared.Scope == "" {
		return "mandatory"
	}
	return declared.Scope
}

func faultOf(declared Case) string {
	if declared.FaultClass == "" {
		return "none"
	}
	return declared.FaultClass
}

func digestOf(path string) string {
	body, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func rowColumns() []string {
	return []string{"ledger_id", "case", "prd_requirements", "scope", "floor", "substrate_tier", "fault_class", "run_identity", "actual_result", "state", "evidence_location", "gap_note"}
}

type Ledger struct {
	directory   string
	rows        []Row
	tier        map[string]string
	attestation map[string]Attestation
	violations  []string
}

func LoadLedger(directory string) (*Ledger, error) {
	ledger := &Ledger{directory: directory, tier: map[string]string{}, attestation: map[string]Attestation{}}
	body, err := os.ReadFile(filepath.Join(directory, "evidence-ledger.md"))
	if err != nil {
		return nil, fmt.Errorf("acceptance: cannot read the evidence ledger: %w", err)
	}
	if strings.Contains(string(body), "tier: T0") {
		ledger.violations = append(ledger.violations, "the evidence ledger carries a T0 record")
	}
	rows, err := parseRows(string(body))
	if err != nil {
		return nil, err
	}
	ledger.rows = rows
	attestations, err := loadAttestations(filepath.Join(directory, "attestations"))
	if err != nil {
		return nil, err
	}
	for _, attestation := range attestations {
		ledger.attestation[attestation.RunIdentity] = attestation
	}
	return ledger, nil
}

func parseRows(body string) ([]Row, error) {
	lines := strings.Split(body, "\n")
	start := -1
	for index, line := range lines {
		if strings.TrimSpace(line) == "## Rows" {
			start = index + 1
			break
		}
	}
	if start < 0 {
		return nil, nil
	}
	var header []string
	rows := []Row{}
	for _, line := range lines[start:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if header != nil {
				break
			}
			continue
		}
		if !strings.HasPrefix(trimmed, "|") {
			if header != nil {
				break
			}
			continue
		}
		cells := cellsOf(trimmed)
		if header == nil {
			header = cells
			if strings.Join(header, ",") != strings.Join(rowColumns(), ",") {
				return nil, fmt.Errorf("acceptance: the ledger rows carry the columns %v, want %v", header, rowColumns())
			}
			continue
		}
		if isSeparator(cells) {
			continue
		}
		row, err := rowOf(header, cells)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func cellsOf(line string) []string {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
	cells := []string{}
	for _, cell := range strings.Split(trimmed, "|") {
		cells = append(cells, strings.TrimSpace(cell))
	}
	return cells
}

func isSeparator(cells []string) bool {
	for _, cell := range cells {
		if strings.Trim(cell, "-: ") != "" {
			return false
		}
	}
	return true
}

func rowOf(header []string, cells []string) (Row, error) {
	if len(cells) != len(header) {
		return Row{}, fmt.Errorf("acceptance: the ledger row %v carries %d cells, want %d", cells, len(cells), len(header))
	}
	field := map[string]string{}
	for index, name := range header {
		field[name] = cells[index]
	}
	return Row{
		LedgerID:         field["ledger_id"],
		Case:             field["case"],
		Requirements:     strings.Fields(strings.ReplaceAll(field["prd_requirements"], ",", " ")),
		Scope:            field["scope"],
		Floor:            Floor(field["floor"]),
		SubstrateTier:    field["substrate_tier"],
		FaultClass:       field["fault_class"],
		RunIdentity:      field["run_identity"],
		ActualResult:     field["actual_result"],
		State:            field["state"],
		EvidenceLocation: field["evidence_location"],
		GapNote:          field["gap_note"],
	}, nil
}

func loadAttestations(directory string) ([]Attestation, error) {
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	held := []Attestation{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".attestation.json") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(directory, entry.Name()))
		if err != nil {
			return nil, err
		}
		var attestation Attestation
		if err := json.Unmarshal(body, &attestation); err != nil {
			return nil, fmt.Errorf("acceptance: the attestation %s does not decode: %w", entry.Name(), err)
		}
		held = append(held, attestation)
	}
	return held, nil
}

func (l *Ledger) Rows() []Row {
	return l.rows
}

func (l *Ledger) Violations() []string {
	seen := map[string]bool{}
	reported := append([]string{}, l.violations...)
	for _, row := range l.rows {
		reported = append(reported, l.violationOf(row, seen)...)
	}
	return reported
}

func (l *Ledger) Validate() error {
	if reported := l.Violations(); len(reported) != 0 {
		return fmt.Errorf("acceptance: the evidence ledger holds %d violation(s): %s", len(reported), strings.Join(reported, "; "))
	}
	return nil
}

func (l *Ledger) violationOf(row Row, seen map[string]bool) []string {
	reported := []string{}
	if row.LedgerID == "" || row.Case == "" || row.RunIdentity == "" || row.EvidenceLocation == "" || row.GapNote == "" {
		reported = append(reported, fmt.Sprintf("the row %q leaves a cell empty", row.LedgerID))
	}
	if seen[row.LedgerID] {
		reported = append(reported, fmt.Sprintf("the ledger id %q is reused", row.LedgerID))
	}
	seen[row.LedgerID] = true
	if row.SubstrateTier == "T0" {
		reported = append(reported, fmt.Sprintf("the row %q is a T0 record: a self-check is never a ledger row", row.LedgerID))
	}
	if row.SubstrateTier != "T1" && row.SubstrateTier != "T0" {
		reported = append(reported, fmt.Sprintf("the row %q names the substrate tier %q", row.LedgerID, row.SubstrateTier))
	}
	if row.Floor != FloorEL8 && row.Floor != FloorEL9 {
		reported = append(reported, fmt.Sprintf("the row %q names the floor %q", row.LedgerID, row.Floor))
	}
	switch row.State {
	case RowStateExecuted, RowStatePendingOwner, RowStateNoCarrier:
	default:
		reported = append(reported, fmt.Sprintf("the row %q names the state %q", row.LedgerID, row.State))
	}
	switch row.ActualResult {
	case "pass", "fail", "not-run":
	default:
		reported = append(reported, fmt.Sprintf("the row %q names the actual result %q", row.LedgerID, row.ActualResult))
	}
	switch row.Scope {
	case "mandatory", "optional", "deferred", "excluded":
	default:
		reported = append(reported, fmt.Sprintf("the row %q names the scope %q", row.LedgerID, row.Scope))
	}
	switch row.FaultClass {
	case "none", "in-guest", "hypervisor", "guest-loss":
	default:
		reported = append(reported, fmt.Sprintf("the row %q names the fault class %q", row.LedgerID, row.FaultClass))
	}
	if row.State == RowStateExecuted {
		if row.ActualResult == "not-run" {
			reported = append(reported, fmt.Sprintf("the row %q is executed and not run", row.LedgerID))
		}
		reported = append(reported, l.attestationViolationOf(row)...)
	} else if row.GapNote == None {
		reported = append(reported, fmt.Sprintf("the row %q is %s and names no gap", row.LedgerID, row.State))
	}
	if row.State == RowStateExecuted && row.ActualResult != "pass" && row.GapNote == None {
		reported = append(reported, fmt.Sprintf("the row %q did not pass and names no gap", row.LedgerID))
	}
	return reported
}

func (l *Ledger) attestationViolationOf(row Row) []string {
	attestation, held := l.attestation[row.RunIdentity]
	if !held {
		return []string{fmt.Sprintf("the executed row %q carries no attestation for the run %s", row.LedgerID, row.RunIdentity)}
	}
	if attestation.Floor != row.Floor {
		return []string{fmt.Sprintf("the row %q is a %s result backed by an attestation of the %s floor", row.LedgerID, row.Floor, attestation.Floor)}
	}
	if attestation.Tier != "T1" {
		return []string{fmt.Sprintf("the row %q is backed by an attestation of the %s tier", row.LedgerID, attestation.Tier)}
	}
	for _, ran := range attestation.Cases {
		if ran == row.Case {
			return nil
		}
	}
	return []string{fmt.Sprintf("the attestation of the run %s does not carry the case %s", row.RunIdentity, row.Case)}
}

func rowRecord(row Row) []string {
	return []string{
		row.LedgerID,
		row.Case,
		strings.Join(row.Requirements, ", "),
		row.Scope,
		string(row.Floor),
		row.SubstrateTier,
		row.FaultClass,
		row.RunIdentity,
		row.ActualResult,
		row.State,
		row.EvidenceLocation,
		row.GapNote,
	}
}

func Render(rows []Row) string {
	var body strings.Builder
	body.WriteString("## Rows\n\n| " + strings.Join(rowColumns(), " | ") + " |\n")
	body.WriteString("|" + strings.Repeat(" --- |", len(rowColumns())) + "\n")
	for _, row := range rows {
		body.WriteString("| " + strings.Join(rowRecord(row), " | ") + " |\n")
	}
	return body.String()
}
