package acceptance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Identity struct {
	Date     time.Time
	Sequence int
	Driver   string
}

func (i Identity) String() string {
	return fmt.Sprintf("%s/%d/%s", i.Date.UTC().Format("2006-01-02"), i.Sequence, i.Driver)
}

func (i Identity) File() string {
	return fmt.Sprintf("%s-%04d-%s", i.Date.UTC().Format("2006-01-02"), i.Sequence, i.Driver)
}

type CaseOutcome struct {
	Case         string `json:"case"`
	Phase        Phase  `json:"phase"`
	ActualResult string `json:"actual_result"`
	Note         string `json:"note,omitempty"`
}

type Record struct {
	RunIdentity string        `json:"run_identity"`
	Plan        string        `json:"plan"`
	Floor       Floor         `json:"floor"`
	StartedAt   time.Time     `json:"started_at"`
	FinishedAt  time.Time     `json:"finished_at"`
	Before      State         `json:"before"`
	After       State         `json:"after"`
	Cases       []CaseOutcome `json:"cases"`
}

type Attestation struct {
	RunIdentity        string    `json:"run_identity"`
	Plan               string    `json:"plan"`
	Substrate          string    `json:"substrate"`
	Tier               string    `json:"substrate_tier"`
	Floor              Floor     `json:"floor"`
	Kernel             string    `json:"kernel"`
	SELinux            string    `json:"selinux"`
	ArtifactAndRuntime string    `json:"artifact_and_runtime"`
	Accounts           []string  `json:"accounts"`
	Units              []string  `json:"units"`
	Packages           []string  `json:"packages"`
	Missing            []string  `json:"missing"`
	Cases              []string  `json:"cases"`
	StartedAt          time.Time `json:"started_at"`
	FinishedAt         time.Time `json:"finished_at"`
	NotProven          string    `json:"what_it_does_not_prove"`
}

type Outcome struct {
	Attestation Attestation
	Record      Record
	Location    string
}

type FloorMismatch struct {
	Declared Floor
	Found    Floor
}

func (f FloorMismatch) Error() string {
	return fmt.Sprintf("acceptance: the plan declares the %s floor and the host is %s", f.Declared, f.Found)
}

var ErrNoHost = errors.New("acceptance: no host target is addressed")

var ErrNoArtifact = errors.New("acceptance: the run declares no artifact and runtime")

type Runner struct {
	Plan      Plan
	Host      HostTarget
	Identity  Identity
	Substrate string
	Artifact  string
	NotProven string
	Directory string
	Lease     *Lease
	Now       func() time.Time
}

func (r *Runner) Run(ctx context.Context) (Outcome, error) {
	if r.Host == nil {
		return Outcome{}, ErrNoHost
	}
	if strings.TrimSpace(r.Artifact) == "" {
		return Outcome{}, ErrNoArtifact
	}
	if r.Lease != nil {
		release, err := r.Lease.Acquire(ctx)
		if err != nil {
			return Outcome{}, err
		}
		defer release()
	}
	ordered, err := r.Plan.ordered()
	if err != nil {
		return Outcome{}, err
	}
	now := r.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}

	started := now()
	before, err := CaptureState(ctx, r.Host)
	if err != nil {
		return Outcome{}, err
	}
	if before.Floor != r.Plan.Floor {
		return Outcome{}, FloorMismatch{Declared: r.Plan.Floor, Found: before.Floor}
	}
	if err := Reclaim(ctx, r.Host, r.Plan.Reclaimable()); err != nil {
		return Outcome{}, err
	}

	outcomes := make([]CaseOutcome, 0, len(ordered))
	ran := []string{}
	var failure error
	for _, declared := range ordered {
		if declared.Run == nil {
			outcomes = append(outcomes, CaseOutcome{Case: declared.ID, Phase: declared.Phase, ActualResult: "not-run", Note: declared.GapNote})
			continue
		}
		ran = append(ran, declared.ID)
		note := ""
		outcome := "pass"
		if err := declared.Run(ctx, r.Host); err != nil {
			outcome = "fail"
			note = err.Error()
			failure = fmt.Errorf("acceptance: the case %s failed: %w", declared.ID, err)
		}
		outcomes = append(outcomes, CaseOutcome{Case: declared.ID, Phase: declared.Phase, ActualResult: outcome, Note: note})
		if failure != nil {
			break
		}
	}

	after, captureErr := CaptureState(ctx, r.Host)
	if failure == nil && captureErr != nil {
		failure = captureErr
	}
	if failure == nil {
		if err := AssertEndState(ctx, r.Host, after, r.Plan.EndState); err != nil {
			failure = err
		}
	}

	record := Record{RunIdentity: r.Identity.String(), Plan: r.Plan.ID, Floor: before.Floor, StartedAt: started, FinishedAt: now(), Before: before, After: after, Cases: outcomes}
	attestation := Attestation{
		RunIdentity:        r.Identity.String(),
		Plan:               r.Plan.ID,
		Substrate:          r.Substrate,
		Tier:               TierOf(r.Host),
		Floor:              after.Floor,
		Kernel:             after.Kernel,
		SELinux:            after.SELinux,
		ArtifactAndRuntime: artifactAndRuntime(r.Artifact, after),
		Accounts:           after.Accounts,
		Units:              after.Units,
		Packages:           after.Packages,
		Missing:            after.Missing,
		Cases:              ran,
		StartedAt:          started,
		FinishedAt:         record.FinishedAt,
		NotProven:          r.NotProven,
	}
	if attestation.Floor == "" {
		attestation.Floor = before.Floor
	}

	outcome := Outcome{Attestation: attestation, Record: record}
	if r.Directory != "" {
		location, err := write(r.Directory, r.Identity, attestation, record)
		if err != nil {
			if failure == nil {
				failure = err
			}
		}
		outcome.Location = location
	}
	return outcome, failure
}

func artifactAndRuntime(artifact string, state State) string {
	parts := []string{artifact, "the " + string(state.Floor) + " floor"}
	if state.Kernel != "" {
		parts = append(parts, "kernel "+state.Kernel)
	}
	return strings.Join(parts, ", ")
}

func write(directory string, identity Identity, attestation Attestation, record Record) (string, error) {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", fmt.Errorf("acceptance: cannot write the run's files: %w", err)
	}
	attested := filepath.Join(directory, identity.File()+".attestation.json")
	encoded, err := json.MarshalIndent(attestation, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(attested, append(encoded, '\n'), 0o644); err != nil {
		return "", err
	}
	recorded, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(directory, identity.File()+".record.json"), append(recorded, '\n'), 0o644); err != nil {
		return "", err
	}
	return attested, nil
}
