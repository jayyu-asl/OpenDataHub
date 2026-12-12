package t0_test

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

const (
	t0RecordDir = "../../docs/r1/t0"
	t0RecordEnv = "ODH_T0_RECORD"

	t0CaseRECM   = "REC-M"
	t0CaseUPGA   = "UPG-A"
	t0CaseTWOCL  = "TWO-CL"
	t0CaseAUDM   = "AUD-M"
	t0CasePRIVP  = "PRIV-P"
	t0CasePRIVA  = "PRIV-A"
	t0CasePRIVB  = "PRIV-B"
	t0CaseACCT   = "ACCT"
	t0CaseDELIV  = "DELIV-OFF"
	t0CaseCORE9P = "CORE-9P"
	t0CaseAGENTO = "AGENT-OPS"

	faultNone    = "none"
	faultInGuest = "in-guest"
)

var (
	t0AcceptanceFiles = []string{
		"../../docs/r1/acceptance/evidence-ledger.md",
		"../../docs/r1/acceptance/ledger-seed.md",
		"../../docs/r1/acceptance/cases.md",
	}
	t0FaultClasses = []string{faultNone, faultInGuest, "hypervisor", "guest-loss"}
)

type t0Record struct {
	Case               string
	Tier               string
	Substrate          string
	FaultClass         string
	Engines            string
	WhatItProves       string
	WhatItDoesNotProve string
	AgentCredentials   string
	NotALedgerRow      string
	RecordedAt         time.Time
	Commit             string
	Run                string
	Observed           []string
	started            time.Time
}

var (
	t0ScenarioStart      = map[string]time.Time{}
	t0ScenarioStartMutex sync.Mutex
)

func TestT0SelfChecks(t *testing.T) {
	before := acceptanceSnapshot(t)
	t.Cleanup(func() {
		after := acceptanceSnapshot(t)
		for name, body := range before {
			if after[name] != body {
				t.Fatalf("%s changed during the T0 self-checks: a self-check never writes an acceptance file", name)
			}
		}
		for _, name := range t0AcceptanceFiles {
			body := after[name]
			if strings.Contains(body, "docs/r1/t0") || strings.Contains(body, "not_a_ledger_row") {
				t.Fatalf("%s refers to a T0 self-check; a T0 record is never a ledger cell", name)
			}
			for _, line := range strings.Split(body, "\n") {
				if strings.Contains(line, "tier: T0") {
					t.Fatalf("%s carries a T0 record line: %s", name, line)
				}
			}
		}

		floor := t0Floor(t)
		for _, caseID := range []string{t0CaseRECM, t0CaseUPGA, t0CaseTWOCL, t0CaseAUDM, t0CasePRIVP, t0CasePRIVA, t0CasePRIVB, t0CaseACCT, t0CaseDELIV, t0CaseCORE9P, t0CaseAGENTO} {
			t0ScenarioStartMutex.Lock()
			notBefore, ran := t0ScenarioStart[caseID]
			t0ScenarioStartMutex.Unlock()
			if !ran {
				continue
			}
			record, recorded := readRecord(t, caseID, floor)
			if !recorded {
				t.Fatalf("%s produced no record for the %s floor this run proves", caseID, floor)
			}
			validateRecord(t, record, caseID, floor, notBefore)

			sibling, held := readRecord(t, caseID, otherFloor(floor))
			if !held {
				if os.Getenv(t0RecordEnv) == "1" {
					continue
				}
				t.Fatalf("%s carries no record for the %s floor: record it with %s=1 %s=%s", caseID, otherFloor(floor), t0RecordEnv, containertest.FloorEnv, otherFloor(floor))
			}
			validateRecord(t, sibling, caseID, otherFloor(floor), time.Time{})
		}
	})

	for _, scenario := range []struct {
		caseID string
		run    func(t *testing.T)
	}{
		{caseID: t0CaseRECM, run: runRECM},
		{caseID: t0CaseUPGA, run: runUPGA},
		{caseID: t0CaseTWOCL, run: runTWOCL},
		{caseID: t0CaseAUDM, run: runAUDM},
		{caseID: t0CasePRIVP, run: runPRIVP},
		{caseID: t0CasePRIVA, run: runPRIVA},
		{caseID: t0CasePRIVB, run: runPRIVB},
		{caseID: t0CaseACCT, run: runACCT},
		{caseID: t0CaseDELIV, run: runDELIVOFF},
		{caseID: t0CaseCORE9P, run: runCORE9P},
		{caseID: t0CaseAGENTO, run: runAGENTOPS},
	} {
		t.Run(scenario.caseID, func(t *testing.T) {
			t.Parallel()
			scenario.run(t)
		})
	}
}

func writeRecord(t *testing.T, record t0Record) {
	t.Helper()

	t0ScenarioStartMutex.Lock()
	t0ScenarioStart[record.Case] = record.started
	t0ScenarioStartMutex.Unlock()
	if os.Getenv(t0RecordEnv) != "1" {
		return
	}

	directory := filepath.Clean(t0RecordDir)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatalf("create the T0 record directory: %v", err)
	}
	if record.Tier != "T0" {
		t.Fatalf("tier = %q, want T0", record.Tier)
	}
	floor := t0Floor(t)

	var body strings.Builder
	body.WriteString("# T0 implementation self-check — " + record.Case + " on the " + strings.ToUpper(string(floor)) + " floor\n\n")
	for _, field := range [][2]string{
		{"case", record.Case},
		{"tier", record.Tier},
		{"substrate", "the " + strings.ToUpper(string(floor)) + " floor (" + containertest.FloorImage(floor) + "), " + record.Substrate},
		{"fault_class", record.FaultClass},
		{"engines", record.Engines},
		{"what_it_proves", record.WhatItProves},
		{"what_it_does_not_prove", record.WhatItDoesNotProve},
	} {
		body.WriteString(field[0] + ": " + field[1] + "\n")
	}
	if record.AgentCredentials != "" {
		body.WriteString("agent_credentials: " + record.AgentCredentials + "\n")
	}
	for _, field := range [][2]string{
		{"not_a_ledger_row", "true"},
		{"recorded_at", record.RecordedAt.UTC().Format(time.RFC3339)},
		{"commit", record.Commit},
		{"run", record.Run},
	} {
		body.WriteString(field[0] + ": " + field[1] + "\n")
	}
	body.WriteString("\n## Observed\n\n")
	for _, line := range record.Observed {
		body.WriteString("- " + line + "\n")
	}

	path := filepath.Join(directory, record.Case+"."+string(floor)+".md")
	if err := os.WriteFile(path, []byte(body.String()), 0o644); err != nil {
		t.Fatalf("write the T0 record %s: %v", path, err)
	}
}

func readRecord(t *testing.T, caseID string, floor containertest.Floor) (t0Record, bool) {
	t.Helper()

	path := filepath.Join(filepath.Clean(t0RecordDir), caseID+"."+string(floor)+".md")
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return t0Record{}, false
	}
	if err != nil {
		t.Fatalf("read the T0 record of %s on the %s floor at %s: %v", caseID, floor, path, err)
	}
	defer func() { _ = file.Close() }()

	record := t0Record{}
	scanner := bufio.NewScanner(file)
	observed := false
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "- "):
			if observed {
				record.Observed = append(record.Observed, strings.TrimPrefix(line, "- "))
			}
			continue
		case line == "## Observed":
			observed = true
			continue
		}
		name, value, found := strings.Cut(line, ": ")
		if !found {
			continue
		}
		switch name {
		case "case":
			record.Case = value
		case "tier":
			record.Tier = value
		case "substrate":
			record.Substrate = value
		case "fault_class":
			record.FaultClass = value
		case "engines":
			record.Engines = value
		case "what_it_proves":
			record.WhatItProves = value
		case "what_it_does_not_prove":
			record.WhatItDoesNotProve = value
		case "agent_credentials":
			record.AgentCredentials = value
		case "not_a_ledger_row":
			record.NotALedgerRow = value
		case "recorded_at":
			recorded, err := time.Parse(time.RFC3339, value)
			if err != nil {
				t.Fatalf("%s records an unparseable recorded_at %q: %v", path, value, err)
			}
			record.RecordedAt = recorded
		case "commit":
			record.Commit = value
		case "run":
			record.Run = value
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read the T0 record %s: %v", path, err)
	}
	return record, true
}

func validateRecord(t *testing.T, record t0Record, caseID string, floor containertest.Floor, started time.Time) {
	t.Helper()

	if record.Case != caseID {
		t.Fatalf("case = %q, want %q", record.Case, caseID)
	}
	if record.Tier != "T0" {
		t.Fatalf("%s tier = %q, want T0", caseID, record.Tier)
	}
	if named := "the " + strings.ToUpper(string(floor)) + " floor (" + containertest.FloorImage(floor) + ")"; !strings.Contains(record.Substrate, named) {
		t.Fatalf("%s substrate = %q, want it to name %s", caseID, record.Substrate, named)
	}
	if !knownFaultClass(record.FaultClass) {
		t.Fatalf("%s fault_class = %q, want one of %v", caseID, record.FaultClass, t0FaultClasses)
	}
	for _, forbidden := range []string{"host", "disk", "switch", "rack"} {
		if strings.Contains(record.FaultClass, forbidden) {
			t.Fatalf("%s claims the physical fault class %q", caseID, record.FaultClass)
		}
	}
	if record.Engines != "postgres, mysql" {
		t.Fatalf("%s engines = %q, want both admitted engines", caseID, record.Engines)
	}
	if len(record.WhatItProves) < 20 {
		t.Fatalf("%s states nothing it proves", caseID)
	}
	if len(record.WhatItDoesNotProve) < 20 {
		t.Fatalf("%s states nothing it does not prove", caseID)
	}
	if caseID == t0CaseCORE9P && record.AgentCredentials == "" {
		t.Fatalf("%s states no agent_credentials line", caseID)
	}
	if record.NotALedgerRow != "true" {
		t.Fatalf("%s not_a_ledger_row = %q, want true", caseID, record.NotALedgerRow)
	}
	if os.Getenv(t0RecordEnv) == "1" && !started.IsZero() && record.RecordedAt.Before(started.Add(-time.Minute)) {
		t.Fatalf("%s was recorded at %s, before this run started at %s", caseID, record.RecordedAt, started)
	}
	if record.Commit == "" {
		t.Fatalf("%s records no commit", caseID)
	}
	if !strings.Contains(record.Run, "tests/t0") {
		t.Fatalf("%s records no run identity: %q", caseID, record.Run)
	}
	if len(record.Observed) < 3 {
		t.Fatalf("%s observes %d steps, want the executed scenario", caseID, len(record.Observed))
	}
}

func t0Floor(t *testing.T) containertest.Floor {
	t.Helper()

	floor, err := containertest.FloorFromEnv()
	if err != nil {
		t.Fatalf("the T0 self-check cannot say which floor it proves: %v", err)
	}
	return floor
}

func otherFloor(floor containertest.Floor) containertest.Floor {
	if floor == containertest.FloorEL8 {
		return containertest.FloorEL9
	}
	return containertest.FloorEL8
}

func knownFaultClass(class string) bool {
	for _, known := range t0FaultClasses {
		if class == known {
			return true
		}
	}
	return false
}

func acceptanceSnapshot(t *testing.T) map[string]string {
	t.Helper()

	snapshot := make(map[string]string, len(t0AcceptanceFiles))
	for _, name := range t0AcceptanceFiles {
		body, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		snapshot[name] = string(body)
	}
	return snapshot
}

func currentCommit(t *testing.T) string {
	t.Helper()

	command := exec.Command("git", "rev-parse", "HEAD")
	output, err := command.Output()
	if err != nil {
		if version.Commit != "" {
			return version.Commit
		}
		t.Fatalf("read the commit of the worktree: %v", err)
	}
	return strings.TrimSpace(string(output))
}

func clearRecord(t *testing.T, caseID string) {
	t.Helper()

	if os.Getenv(t0RecordEnv) != "1" {
		return
	}
	path := filepath.Join(filepath.Clean(t0RecordDir), caseID+"."+string(t0Floor(t))+".md")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatalf("clear the stale T0 record %s: %v", path, err)
	}
}
