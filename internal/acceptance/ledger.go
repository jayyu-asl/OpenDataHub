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
	LedgerID             string
	Requirement          string
	SourceDecision       string
	Case                 string
	Scope                string
	Floor                Floor
	PathAndConfiguration string
	ArtifactAndRuntime   string
	Topology             string
	SubstrateTier        string
	FaultClass           string
	Fixture              string
	ExpectedResult       string
	NumericGate          string
	ActualResult         string
	RunIdentity          string
	EvidenceLocation     string
	OwnerRole            string
	TechnicalApproval    string
	State                string
	GapNote              string
}

type rowColumn struct {
	name     string
	read     func(Row) string
	write    func(*Row, string)
	declared func(Case) string
}

var rowTable = []rowColumn{
	{name: "ledger_id", read: func(r Row) string { return r.LedgerID }, write: func(r *Row, value string) { r.LedgerID = value }},
	{name: "prd_requirements", read: func(r Row) string { return r.Requirement }, write: func(r *Row, value string) { r.Requirement = value }},
	{name: "source_decision", read: func(r Row) string { return r.SourceDecision }, write: func(r *Row, value string) { r.SourceDecision = value }, declared: func(c Case) string { return c.SourceDecision }},
	{name: "case", read: func(r Row) string { return r.Case }, write: func(r *Row, value string) { r.Case = value }},
	{name: "scope", read: func(r Row) string { return r.Scope }, write: func(r *Row, value string) { r.Scope = value }, declared: func(c Case) string { return c.Scope }},
	{name: "floor", read: func(r Row) string { return string(r.Floor) }, write: func(r *Row, value string) { r.Floor = Floor(value) }},
	{name: "path_and_configuration", read: func(r Row) string { return r.PathAndConfiguration }, write: func(r *Row, value string) { r.PathAndConfiguration = value }, declared: func(c Case) string { return c.PathAndConfiguration }},
	{name: "artifact_and_runtime", read: func(r Row) string { return r.ArtifactAndRuntime }, write: func(r *Row, value string) { r.ArtifactAndRuntime = value }},
	{name: "topology", read: func(r Row) string { return r.Topology }, write: func(r *Row, value string) { r.Topology = value }, declared: func(c Case) string { return c.Topology }},
	{name: "substrate_tier", read: func(r Row) string { return r.SubstrateTier }, write: func(r *Row, value string) { r.SubstrateTier = value }},
	{name: "fault_class", read: func(r Row) string { return r.FaultClass }, write: func(r *Row, value string) { r.FaultClass = value }, declared: func(c Case) string { return c.FaultClass }},
	{name: "fixture", read: func(r Row) string { return r.Fixture }, write: func(r *Row, value string) { r.Fixture = value }, declared: func(c Case) string { return c.Fixture }},
	{name: "expected_result", read: func(r Row) string { return r.ExpectedResult }, write: func(r *Row, value string) { r.ExpectedResult = value }, declared: func(c Case) string { return c.ExpectedResult }},
	{name: "numeric_gate", read: func(r Row) string { return r.NumericGate }, write: func(r *Row, value string) { r.NumericGate = value }, declared: func(c Case) string { return c.NumericGate }},
	{name: "actual_result", read: func(r Row) string { return r.ActualResult }, write: func(r *Row, value string) { r.ActualResult = value }},
	{name: "run_identity", read: func(r Row) string { return r.RunIdentity }, write: func(r *Row, value string) { r.RunIdentity = value }},
	{name: "evidence_location", read: func(r Row) string { return r.EvidenceLocation }, write: func(r *Row, value string) { r.EvidenceLocation = value }},
	{name: "owner_role", read: func(r Row) string { return r.OwnerRole }, write: func(r *Row, value string) { r.OwnerRole = value }, declared: func(c Case) string { return c.OwnerRole }},
	{name: "technical_approval", read: func(r Row) string { return r.TechnicalApproval }, write: func(r *Row, value string) { r.TechnicalApproval = value }, declared: func(c Case) string { return c.TechnicalApproval }},
	{name: "state", read: func(r Row) string { return r.State }, write: func(r *Row, value string) { r.State = value }},
	{name: "gap_note", read: func(r Row) string { return r.GapNote }, write: func(r *Row, value string) { r.GapNote = value }},
}

func rowColumns() []string {
	names := make([]string, 0, len(rowTable))
	for _, column := range rowTable {
		names = append(names, column.name)
	}
	return names
}

func Derive(plan Plan, outcome Outcome) ([]Row, error) {
	if !plan.Acceptance {
		return nil, fmt.Errorf("acceptance: the plan %s is the substrate's own contract, so its run derives no ledger row", plan.ID)
	}
	cases := map[string]Case{}
	for _, declared := range plan.Cases {
		cases[declared.ID] = declared
	}
	digest := ""
	if outcome.Location != "" {
		digest = digestOf(outcome.Location)
	}
	rows := []Row{}
	for _, recorded := range outcome.Record.Cases {
		declared, known := cases[recorded.Case]
		if !known {
			continue
		}
		if err := declaredFieldsOf(plan, declared); err != nil {
			return nil, err
		}
		state := RowStateExecuted
		gap := None
		if recorded.ActualResult == "not-run" {
			state = RowStatePendingOwner
			gap = declared.GapNote
			if gap == "" {
				return nil, fmt.Errorf("acceptance: the plan %s declares the case %s as not run without its gap_note", plan.ID, declared.ID)
			}
		} else if recorded.ActualResult != "pass" {
			gap = recorded.Note
		}
		evidence := None
		if state == RowStateExecuted {
			evidence = outcome.Location
			if digest != "" {
				evidence += "#sha256:" + digest
			}
		}
		for _, requirement := range declared.Requirements {
			rows = append(rows, Row{
				LedgerID:             ledgerID(plan, declared.ID, requirement, outcome),
				Requirement:          requirement,
				SourceDecision:       declared.SourceDecision,
				Case:                 declared.ID,
				Scope:                declared.Scope,
				Floor:                outcome.Record.Floor,
				PathAndConfiguration: declared.PathAndConfiguration,
				ArtifactAndRuntime:   outcome.Attestation.ArtifactAndRuntime,
				Topology:             declared.Topology,
				SubstrateTier:        outcome.Attestation.Tier,
				FaultClass:           declared.FaultClass,
				Fixture:              declared.Fixture,
				ExpectedResult:       declared.ExpectedResult,
				NumericGate:          declared.NumericGate,
				ActualResult:         recorded.ActualResult,
				RunIdentity:          outcome.Record.RunIdentity,
				EvidenceLocation:     evidence,
				OwnerRole:            declared.OwnerRole,
				TechnicalApproval:    declared.TechnicalApproval,
				State:                state,
				GapNote:              gap,
			})
		}
	}
	return rows, nil
}

func declaredFieldsOf(plan Plan, declared Case) error {
	if len(declared.Requirements) == 0 {
		return fmt.Errorf("acceptance: the plan %s declares the case %s without a requirement", plan.ID, declared.ID)
	}
	for _, column := range rowTable {
		if column.declared == nil {
			continue
		}
		if strings.TrimSpace(column.declared(declared)) == "" {
			return fmt.Errorf("acceptance: the plan %s declares the case %s without its %s", plan.ID, declared.ID, column.name)
		}
	}
	return nil
}

func ledgerID(plan Plan, caseID string, requirement string, outcome Outcome) string {
	return strings.Join([]string{plan.ID, caseID, requirement, string(outcome.Record.Floor), strings.ReplaceAll(outcome.Record.RunIdentity, "/", "-")}, "-")
}

func digestOf(path string) string {
	body, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

type seedSet struct {
	anyFloor map[string]bool
	floors   map[string]map[Floor]bool
}

func (s seedSet) carries(caseID string, floor Floor) bool {
	if s.anyFloor[caseID] {
		return true
	}
	return s.floors[caseID][floor]
}

type Ledger struct {
	directory   string
	rows        []Row
	seed        seedSet
	attestation map[string]Attestation
	violations  []string
}

func LoadLedger(directory string) (*Ledger, error) {
	ledger := &Ledger{directory: directory, attestation: map[string]Attestation{}}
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
	seed, err := loadSeed(filepath.Join(directory, "ledger-seed.md"))
	if err != nil {
		return nil, err
	}
	ledger.seed = seed
	attestations, err := loadAttestations(filepath.Join(directory, "attestations"))
	if err != nil {
		return nil, err
	}
	for _, attestation := range attestations {
		ledger.attestation[attestation.RunIdentity] = attestation
	}
	return ledger, nil
}

func loadSeed(path string) (seedSet, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return seedSet{}, fmt.Errorf("acceptance: the ledger cannot be validated without its seed: %w", err)
	}
	seeded := seedSet{anyFloor: map[string]bool{}, floors: map[string]map[Floor]bool{}}
	header := false
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			if header {
				break
			}
			continue
		}
		cells := cellsOf(trimmed)
		if !header {
			if cells[0] != "Seed id" {
				continue
			}
			header = true
			continue
		}
		if isSeparator(cells) || len(cells) < 2 {
			continue
		}
		if caseID, floor, floored := seededCaseOf(cells[1]); caseID != "" {
			if !floored {
				seeded.anyFloor[caseID] = true
				continue
			}
			if seeded.floors[caseID] == nil {
				seeded.floors[caseID] = map[Floor]bool{}
			}
			seeded.floors[caseID][floor] = true
		}
	}
	if !header {
		return seedSet{}, fmt.Errorf("acceptance: the ledger seed %s carries no seed table", path)
	}
	return seeded, nil
}

func seededCaseOf(cell string) (string, Floor, bool) {
	trimmed := strings.TrimSpace(cell)
	name := trimmed
	floor := Floor("")
	floored := false
	if open := strings.Index(trimmed, "("); open >= 0 {
		if close := strings.Index(trimmed[open:], ")"); close > 0 {
			name = strings.TrimSpace(trimmed[:open])
			named := strings.ToLower(strings.TrimSpace(trimmed[open+1 : open+close]))
			if named == string(FloorEL8) || named == string(FloorEL9) {
				floor = Floor(named)
				floored = true
			}
		}
	}
	if name == "" {
		return "", Floor(""), false
	}
	return name, floor, floored
}

func parseRows(body string) ([]Row, error) {
	document := strings.Split(body, "\n")
	start := -1
	for index, line := range document {
		if strings.TrimSpace(line) == "## Rows" {
			start = index + 1
			break
		}
	}
	if start < 0 {
		return nil, nil
	}
	header := false
	rows := []Row{}
	for _, line := range document[start:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if header {
				break
			}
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
			if strings.Join(cells, ",") != strings.Join(rowColumns(), ",") {
				return nil, fmt.Errorf("acceptance: the ledger rows carry the columns %v, want %v", cells, rowColumns())
			}
			header = true
			continue
		}
		if isSeparator(cells) {
			continue
		}
		row, err := rowOf(cells)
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

func rowOf(cells []string) (Row, error) {
	if len(cells) != len(rowTable) {
		return Row{}, fmt.Errorf("acceptance: the ledger row %v carries %d cells, want %d", cells, len(cells), len(rowTable))
	}
	row := Row{}
	for index, cell := range cells {
		rowTable[index].write(&row, cell)
	}
	return row, nil
}

func loadAttestations(directory string) ([]Attestation, error) {
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	carried := []Attestation{}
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
		carried = append(carried, attestation)
	}
	return carried, nil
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
	for _, column := range rowTable {
		if strings.TrimSpace(column.read(row)) == "" {
			reported = append(reported, fmt.Sprintf("the row %q leaves the cell %s empty", row.LedgerID, column.name))
		}
	}
	if seen[row.LedgerID] {
		reported = append(reported, fmt.Sprintf("the ledger id %q is reused", row.LedgerID))
	}
	seen[row.LedgerID] = true
	if !l.seed.carries(row.Case, row.Floor) {
		reported = append(reported, fmt.Sprintf("the row %q names the case %s on the %s floor, which the ledger seed does not carry", row.LedgerID, row.Case, row.Floor))
	}
	if row.SubstrateTier == TierT0 {
		reported = append(reported, fmt.Sprintf("the row %q is a T0 record: a self-check is never a ledger row", row.LedgerID))
	}
	if row.SubstrateTier != TierT1 && row.SubstrateTier != TierT0 {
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
		reported = append(reported, l.evidenceViolationOf(row)...)
		reported = append(reported, l.attestationViolationOf(row)...)
	} else if row.GapNote == None {
		reported = append(reported, fmt.Sprintf("the row %q is %s and names no gap", row.LedgerID, row.State))
	}
	if row.State == RowStateExecuted && row.ActualResult != "pass" && row.GapNote == None {
		reported = append(reported, fmt.Sprintf("the row %q did not pass and names no gap", row.LedgerID))
	}
	return reported
}

func (l *Ledger) evidenceViolationOf(row Row) []string {
	location, digest, carried := strings.Cut(row.EvidenceLocation, "#sha256:")
	if !carried {
		return []string{fmt.Sprintf("the row %q names the evidence %q without its digest", row.LedgerID, row.EvidenceLocation)}
	}
	if _, err := hex.DecodeString(digest); err != nil || len(digest) != 64 {
		return []string{fmt.Sprintf("the row %q names the digest %q, which is no sha256 digest", row.LedgerID, digest)}
	}
	resolved := location
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(l.directory, resolved)
	}
	if _, err := os.ReadFile(resolved); err != nil {
		return nil
	}
	if found := digestOf(resolved); found != digest {
		return []string{fmt.Sprintf("the evidence of the row %q is %s, not the %s its digest names", row.LedgerID, found, digest)}
	}
	return nil
}

func (l *Ledger) attestationViolationOf(row Row) []string {
	attestation, carried := l.attestation[row.RunIdentity]
	if !carried {
		return []string{fmt.Sprintf("the executed row %q carries no attestation for the run %s", row.LedgerID, row.RunIdentity)}
	}
	if attestation.Floor != row.Floor {
		return []string{fmt.Sprintf("the row %q is a %s result backed by an attestation of the %s floor", row.LedgerID, row.Floor, attestation.Floor)}
	}
	if attestation.Tier != TierT1 {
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
	cells := make([]string, 0, len(rowTable))
	for _, column := range rowTable {
		cells = append(cells, column.read(row))
	}
	return cells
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
