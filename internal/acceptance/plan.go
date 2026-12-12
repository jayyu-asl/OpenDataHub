package acceptance

import (
	"context"
	"fmt"
	"strings"
)

type Phase string

const (
	PhaseInstall Phase = "install"
	PhaseObserve Phase = "observe"
	PhaseUpgrade Phase = "upgrade"
	PhaseRecover Phase = "recover"
)

func Phases() []Phase {
	return []Phase{PhaseInstall, PhaseObserve, PhaseUpgrade, PhaseRecover}
}

func (p Phase) known() bool {
	for _, declared := range Phases() {
		if p == declared {
			return true
		}
	}
	return false
}

type Case struct {
	ID                   string
	Phase                Phase
	Requirements         []string
	SourceDecision       string
	Scope                string
	PathAndConfiguration string
	Topology             string
	FaultClass           string
	Fixture              string
	ExpectedResult       string
	NumericGate          string
	OwnerRole            string
	TechnicalApproval    string
	Creates              []string
	GapNote              string
	Run                  func(ctx context.Context, host HostTarget) error
}

type PathState struct {
	Path  string
	Owner string
	Group string
	Mode  string
}

type EndState struct {
	Accounts []string
	Units    []string
	Packages []string
	Paths    []PathState
}

type Plan struct {
	ID         string
	Floor      Floor
	Acceptance bool
	Cases      []Case
	EndState   EndState
}

func (p Plan) Reclaimable() []string {
	paths := []string{}
	for _, declared := range p.Cases {
		paths = append(paths, declared.Creates...)
	}
	return paths
}

func (p Plan) ordered() ([]Case, error) {
	ordered := []Case{}
	seen := map[string]bool{}
	for _, phase := range Phases() {
		for _, declared := range p.Cases {
			if declared.Phase != phase {
				continue
			}
			if seen[declared.ID] {
				return nil, fmt.Errorf("acceptance: the plan %s declares the case %s twice", p.ID, declared.ID)
			}
			if declared.ID == "" {
				return nil, fmt.Errorf("acceptance: the plan %s declares a case of the %s phase with no identifier", p.ID, phase)
			}
			seen[declared.ID] = true
			ordered = append(ordered, declared)
		}
	}
	for _, declared := range p.Cases {
		if !declared.Phase.known() {
			return nil, fmt.Errorf("acceptance: the case %s names no lifecycle phase: %q", declared.ID, declared.Phase)
		}
	}
	return ordered, nil
}

func Reclaim(ctx context.Context, host HostTarget, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	result, err := host.Exec(ctx, "root", nil, append([]string{"rm", "-rf"}, paths...))
	if err != nil {
		return fmt.Errorf("acceptance: cannot reclaim %v: %w", paths, err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("acceptance: reclaiming %v exited %d: %s", paths, result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	return nil
}

func AssertEndState(ctx context.Context, host HostTarget, state State, declared EndState) error {
	for _, account := range declared.Accounts {
		if host.AccountOf(account) == "" {
			return fmt.Errorf("acceptance: the declared account %s is absent", account)
		}
	}
	named := unitNames(state)
	for _, unit := range declared.Units {
		if !named[unit] {
			return fmt.Errorf("acceptance: the declared unit %s is absent", unit)
		}
	}
	installed := packageNames(state)
	for _, name := range declared.Packages {
		if !installed[name] {
			return fmt.Errorf("acceptance: the declared package %s is absent", name)
		}
	}
	for _, path := range declared.Paths {
		result, err := host.Exec(ctx, "root", nil, []string{"stat", "-c", "%U:%G:%a", path.Path})
		if err != nil {
			return err
		}
		found := ""
		if result.ExitCode == 0 {
			found = strings.TrimSpace(result.Stdout)
		}
		want := path.Owner + ":" + path.Group + ":" + path.Mode
		if found != want {
			return fmt.Errorf("acceptance: the declared path %s is %q, want %s", path.Path, found, want)
		}
	}
	return nil
}
