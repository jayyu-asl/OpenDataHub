package roleprep

import (
	"context"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

const (
	getentPath  = "/usr/bin/getent"
	findmntPath = "/usr/bin/findmnt"
	dfPath      = "/usr/bin/df"
)

type runner struct {
	steprun.Runner
	manifest   rolemanifest.Manifest
	principal  api.Principal
	cluster    string
	host       inventory.Host
	placements []Placement
	dataPaths  []DataPath
	required   []string
}

func (r *runner) placementOf(claimed attempt.ManagedClaimed) (Placement, bool) {
	for _, placement := range r.placements {
		if placement.Role == claimed.Service && placement.ID == claimed.Instance {
			return placement, true
		}
	}
	return Placement{}, false
}

func (r *runner) records(ctx context.Context, database string) ([][]string, error) {
	result, err := r.Run(ctx, []string{getentPath, database}, nil)
	if err != nil {
		return nil, err
	}
	if result.ExitCode != 0 {
		return nil, nil
	}
	records := make([][]string, 0, 32)
	for _, line := range strings.Split(result.Stdout, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		records = append(records, strings.Split(trimmed, ":"))
	}
	return records, nil
}

func (r *runner) identityConflict(ctx context.Context, placement Placement) (string, error) {
	accounts, err := r.records(ctx, "passwd")
	if err != nil {
		return "", err
	}
	identifier := ""
	for _, record := range accounts {
		if len(record) >= 4 && record[0] == placement.Account {
			identifier = record[2]
			break
		}
	}
	if identifier != "" {
		for _, record := range accounts {
			if len(record) < 4 || record[0] == placement.Account {
				continue
			}
			if record[2] == identifier {
				return ReasonUIDConflict, nil
			}
		}
	}

	groups, err := r.records(ctx, "group")
	if err != nil {
		return "", err
	}
	identifier = ""
	for _, record := range groups {
		if len(record) >= 3 && record[0] == placement.Group {
			identifier = record[2]
			break
		}
	}
	if identifier == "" {
		return "", nil
	}
	declared := r.declaredGroups()
	for _, record := range groups {
		if len(record) < 3 || record[0] == placement.Group || record[2] != identifier {
			continue
		}
		if declared[record[0]] {
			return ReasonGIDConflict, nil
		}
	}
	return "", nil
}

func (r *runner) declaredGroups() map[string]bool {
	declared := map[string]bool{}
	for _, family := range r.manifest.Families {
		declared[family.Group] = true
	}
	for _, management := range r.manifest.ManagementRoles {
		declared[management.Group] = true
	}
	for _, principal := range r.manifest.Principals {
		declared[principal.Group] = true
	}
	return declared
}

func (r *runner) dataPathGate(ctx context.Context, placement Placement) *steprun.Result {
	choice, confirmed := r.dataPathOf(placement)
	if !confirmed {
		return nil
	}

	mounts, refusal := r.mounts(ctx)
	if refusal != nil {
		return refusal
	}
	present := false
	for _, mount := range mounts {
		if mount.Target == choice.MountPoint {
			present = true
			break
		}
	}
	if !present {
		return &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonMountAbsent,
			Observed:    effect.StateAbsent,
			Stop:        true,
		}
	}

	result, err := r.Run(ctx, []string{findmntPath, "--real", "-n", "-o", "TARGET", "--target", choice.Path}, nil)
	if err != nil {
		return &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalCommandFailed,
			Reason:      ReasonCommandFailed,
			Stop:        true,
		}
	}
	target := strings.TrimSpace(result.Stdout)
	if result.ExitCode != 0 || target == "" {
		return &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonDataPathAbsent,
			Observed:    effect.StateAbsent,
			Stop:        true,
		}
	}
	if target != choice.MountPoint {
		return &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonMountAbsent,
			Observed:    effect.StateAbsent,
			Stop:        true,
		}
	}
	return nil
}

func (r *runner) dataPathOf(placement Placement) (DataPath, bool) {
	for _, choice := range r.dataPaths {
		if choice.Role == placement.Role && choice.Instance == placement.Instance {
			return choice, true
		}
	}
	return DataPath{}, false
}

func (r *runner) accounts(ctx context.Context, placement Placement) steprun.Result {
	principalA := r.manifest.Principals[privilege.PrincipalA]
	present, _, err := r.AccountPresent(ctx, principalA.Account)
	if err != nil {
		return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if !present {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonPrincipalAAbsent,
			Observed:    effect.StateAbsent,
			Stop:        true,
		}
	}

	if refusal := r.dataPathGate(ctx, placement); refusal != nil {
		return *refusal
	}

	groupPresent, groupID, err := r.GroupPresent(ctx, placement.Group)
	if err != nil {
		return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	accountPresent, fields, err := r.AccountPresent(ctx, placement.Account)
	if err != nil {
		return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}

	if accountPresent {
		if !groupPresent || len(fields) < 7 || fields[3] != groupID || fields[5] != placement.Home || fields[6] != entry.NologinShell {
			return steprun.Result{
				Outcome:     effect.OutcomeFailed,
				RefusalKind: effect.RefusalWrongTargetState,
				Reason:      ReasonAccountConflict,
				Observed:    effect.StatePresent,
				Stop:        true,
			}
		}
		if reason, err := r.identityConflict(ctx, placement); err != nil {
			return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		} else if reason != "" {
			return steprun.Result{
				Outcome:     effect.OutcomeFailed,
				RefusalKind: effect.RefusalWrongTargetState,
				Reason:      reason,
				Observed:    effect.StatePresent,
				Stop:        true,
			}
		}
		return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent}
	}

	if !groupPresent {
		if _, refusal := r.Privileged(ctx, entry.Entry{
			Command:   entry.GroupaddPath,
			Arguments: []string{"--system", placement.Group},
		}); refusal != nil {
			return *refusal
		}
	}
	if _, refusal := r.Privileged(ctx, entry.Entry{
		Command: entry.UseraddPath,
		Arguments: []string{
			"--system", "--no-create-home", "--gid", placement.Group,
			"--home-dir", placement.Home, "--shell", entry.NologinShell, placement.Account,
		},
	}); refusal != nil {
		return *refusal
	}

	accountPresent, _, err = r.AccountPresent(ctx, placement.Account)
	if err != nil || !accountPresent {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonStateConflict,
			Observed:    effect.StateAbsent,
			Stop:        true,
		}
	}
	if reason, err := r.identityConflict(ctx, placement); err != nil {
		return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	} else if reason != "" {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      reason,
			Observed:    effect.StatePresent,
			Stop:        true,
		}
	}

	if placement.HomeRequired {
		home := privilege.HomeEntry(placement.Account, placement.Group, placement.Home)
		if _, refusal := r.Privileged(ctx, home); refusal != nil {
			return *refusal
		}
		state, present, err := r.PathState(ctx, placement.Home)
		if err != nil || !present || state != privilege.DirectoryState(privilege.HomePlacement(placement.Account, placement.Group)) {
			return steprun.Result{
				Outcome:     effect.OutcomeFailed,
				RefusalKind: effect.RefusalWrongTargetState,
				Reason:      ReasonStateConflict,
				Observed:    effect.StateAbsent,
				Stop:        true,
			}
		}
	}
	return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent}
}

func (r *runner) homes(ctx context.Context, placement Placement) steprun.Result {
	declared := privilege.DirectoryState(privilege.HomePlacement(placement.Account, placement.Group))

	state, present, err := r.PathState(ctx, placement.Home)
	if err != nil {
		return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if !present {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonHomeAbsent,
			Observed:    effect.StateAbsent,
			Stop:        true,
		}
	}
	if state != declared {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonPathConflict,
			Observed:    effect.StatePresent,
			Stop:        true,
		}
	}
	return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent}
}

func (r *runner) paths(ctx context.Context, placement Placement) steprun.Result {
	for _, directory := range placement.Directories {
		placementOf := privilege.DirectoryPlacementOf(directory.Kind, placement.Account, placement.Group)
		expected := privilege.DirectoryState(placementOf)

		state, present, err := r.PathState(ctx, directory.Path)
		if err != nil {
			return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		}
		if present {
			if state != expected {
				return steprun.Result{
					Outcome:     effect.OutcomeFailed,
					RefusalKind: effect.RefusalWrongTargetState,
					Reason:      ReasonPathConflict,
					Observed:    effect.StatePresent,
					Stop:        true,
				}
			}
			continue
		}

		if _, refusal := r.Privileged(ctx, privilege.DirectoryEntry(placementOf, directory.Path)); refusal != nil {
			return *refusal
		}
		state, present, err = r.PathState(ctx, directory.Path)
		if err != nil || !present || state != expected {
			return steprun.Result{
				Outcome:     effect.OutcomeFailed,
				RefusalKind: effect.RefusalWrongTargetState,
				Reason:      ReasonStateConflict,
				Observed:    effect.StateAbsent,
				Stop:        true,
			}
		}
	}
	return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent}
}

func (s *Service) execute(ctx context.Context, session *runner, input RunInput, claimed attempt.ManagedClaimed) (steprun.Result, Placement) {
	var result steprun.Result
	placement, declared := session.placementOf(claimed)
	decided := false
	if _, refusal := session.Listing(ctx, session.required); refusal != nil {
		result = *refusal
		decided = true
	}

	if !decided && !declared {
		result = steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonEntryNotEmitted,
			Stop:        true,
		}
		decided = true
	}

	if !decided {
		switch stepKind(claimed.Step) {
		case StepAccounts:
			result = session.accounts(ctx, placement)
		case StepHomes:
			result = session.homes(ctx, placement)
		case StepPaths:
			result = session.paths(ctx, placement)
		default:
			result = steprun.Result{
				Outcome:     effect.OutcomeFailed,
				RefusalKind: effect.RefusalWrongTargetState,
				Reason:      ReasonEntryNotEmitted,
				Stop:        true,
			}
		}
	}

	result.Probe = claimed.Probe
	if result.RefusalKind != "" {
		result.Operation = claimed.Step
	}
	if result.Missing == nil {
		result.Missing = []string{}
	}

	decision, err := s.attempts.Result(ctx, attempt.ResultInput{
		AgentID:           attempt.HolderManager,
		AttemptID:         claimed.AttemptID,
		Fence:             claimed.Fence,
		Outcome:           result.Outcome,
		RefusalKind:       result.RefusalKind,
		Probe:             result.Probe,
		ObservedState:     result.Observed,
		MissingPrivileges: result.Missing,
		Operation:         result.Operation,
		Command:           result.Command,
		MissingList:       result.MissingList,
		CorrelationID:     input.CorrelationID,
		Source:            attempt.SourceManager,
		Reason:            result.Reason,
	})
	if err != nil {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalCommandFailed,
			Reason:      ReasonCommandFailed,
			Probe:       claimed.Probe,
			Missing:     []string{},
			Stop:        true,
		}, placement
	}
	if !decision.Accepted {
		result.Stop = true
		result.Reason = decision.Reason
	}
	return result, placement
}
