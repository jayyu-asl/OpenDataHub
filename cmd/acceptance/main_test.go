package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/acceptance"
)

const (
	testManifest     = "../../contracts/roles/starter-set.json"
	testSchema       = "../../contracts/roles/role-manifest.schema.json"
	testDistribution = "../../contracts/distribution/distribution-manifest.json"
	testShape        = "../../contracts/distribution/distribution-manifest.schema.json"
)

func TestTheHostContractPlanRunsItsInstallObserveAndRecover(t *testing.T) {
	plan, err := hostContractPlan(testManifest, testSchema, testDistribution, testShape, acceptance.FloorEL9)
	if err != nil {
		t.Fatalf("the host contract plan = %v", err)
	}
	if plan.ID != "host-contract" || plan.Floor != acceptance.FloorEL9 {
		t.Fatalf("the plan = %+v, want the host contract on the declared floor", plan)
	}
	if plan.Acceptance {
		t.Fatalf("the host contract plan declares itself an acceptance plan, so its run would derive a ledger row: %v", plan.Cases)
	}

	phases := map[acceptance.Phase][]string{}
	for _, declared := range plan.Cases {
		phases[declared.Phase] = append(phases[declared.Phase], declared.ID)
		if declared.Run == nil && declared.GapNote == "" {
			t.Fatalf("the case %s is not executable and names no gap", declared.ID)
		}
	}
	for _, phase := range acceptance.Phases() {
		if len(phases[phase]) == 0 {
			t.Fatalf("the plan declares no %s phase", phase)
		}
	}
	executable := []string{}
	for _, declared := range plan.Cases {
		if declared.Run != nil {
			executable = append(executable, declared.ID)
		}
	}
	if strings.Join(executable, ",") != "HOST-LISTS,HOST-FACTS,HOST-RECLAIM" {
		t.Fatalf("the plan executes %v, want the install, observe and recover steps", executable)
	}
	if len(plan.EndState.Paths) != 2 {
		t.Fatalf("the declared end state carries %v, want the two installed lists", plan.EndState.Paths)
	}
	for _, path := range plan.EndState.Paths {
		if !strings.HasPrefix(path.Path, "/etc/sudoers.d/") || path.Mode != "440" || path.Owner != "root" {
			t.Fatalf("the declared end state of %s = %+v", path.Path, path)
		}
	}
	if held := plan.Reclaimable(); len(held) != 1 || held[0] != acceptance.GuestStaging {
		t.Fatalf("the plan reclaims %v, want the staging directory of a killed run", held)
	}
}

func TestTheNextRunIdentityFollowsTheRunsAlreadyAttested(t *testing.T) {
	directory := t.TempDir()
	sequence, err := nextSequence(directory, "operator")
	if err != nil || sequence != 1 {
		t.Fatalf("the first run of the day = %d (%v), want 1", sequence, err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	for _, name := range []string{"-0001-operator", "-0004-operator", "-0002-other"} {
		if err := os.WriteFile(filepath.Join(directory, today+name+".attestation.json"), []byte("{}"), 0o644); err != nil {
			t.Fatalf("write an attestation: %v", err)
		}
	}
	sequence, err = nextSequence(directory, "operator")
	if err != nil || sequence != 5 {
		t.Fatalf("the next run of the day = %d (%v), want 5", sequence, err)
	}
}
