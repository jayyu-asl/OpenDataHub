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
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

const (
	getentPath  = "/usr/bin/getent"
	statPath    = "/usr/bin/stat"
	findmntPath = "/usr/bin/findmnt"
	dfPath      = "/usr/bin/df"
	statFormat  = "%U:%G:%a"
	listingArgv = "--list"
	listingText = entry.SudoPath + " " + entry.NonInteractive + " " + listingArgv
)

type outcome struct {
	outcome     string
	refusalKind string
	reason      string
	probe       string
	observed    string
	missing     []string
	operation   string
	command     string
	missingList string
	stop        bool
}

type runner struct {
	route      Route
	list       privilege.List
	manifest   rolemanifest.Manifest
	principal  api.Principal
	cluster    string
	host       inventory.Host
	placements []Placement
	dataPaths  []DataPath
	required   []string
}

func (r *runner) run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	return r.route.Run(ctx, argv, stdin)
}

func (r *runner) placementOf(claimed attempt.ManagedClaimed) (Placement, bool) {
	for _, placement := range r.placements {
		if placement.Role == claimed.Service && placement.ID == claimed.Instance {
			return placement, true
		}
	}
	return Placement{}, false
}

func (r *runner) privileged(ctx context.Context, command entry.Entry) (sshroute.Result, *outcome) {
	text := command.Text()
	if !r.list.Admits(text) {
		return sshroute.Result{}, &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      ReasonEntryNotEmitted,
			missing:     []string{text},
			command:     text,
			missingList: r.list.Account,
			stop:        true,
		}
	}

	result, err := r.run(ctx, command.SudoArgv(), nil)
	if err != nil {
		return sshroute.Result{}, &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalCommandFailed,
			reason:      ReasonCommandFailed,
			stop:        true,
		}
	}
	if result.ExitCode == 0 {
		return result, nil
	}

	refusal := &outcome{
		outcome:     effect.OutcomeFailed,
		refusalKind: effect.RefusalCommandFailed,
		reason:      ReasonCommandFailed,
		stop:        true,
	}
	probe, probeErr := r.run(ctx, command.PermitProbeArgv(), nil)
	if sshroute.PermitOf(probe, probeErr) == sshroute.PermitDenied {
		refusal.refusalKind = effect.RefusalPolicyRefused
		refusal.reason = ReasonPrivilegesMissing
		refusal.missing = []string{text}
		refusal.command = text
		refusal.missingList = r.list.Account
	}
	return result, refusal
}

func (r *runner) listing(ctx context.Context) (privilege.Comparison, *outcome) {
	refused := func(reason string, missing []string) *outcome {
		return &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      reason,
			missing:     missing,
			command:     listingText,
			missingList: r.list.Account,
			stop:        true,
		}
	}
	result, err := r.run(ctx, []string{entry.SudoPath, entry.NonInteractive, listingArgv}, nil)
	if err != nil || result.ExitCode != 0 {
		return privilege.Comparison{}, refused(ReasonListingRefused, nil)
	}

	effective, err := sudoers.ParseListing(result.Stdout)
	if err != nil {
		return privilege.Comparison{}, refused(ReasonListingRefused, nil)
	}

	comparison := privilege.Compare(r.list.Account, r.required, effective)
	if !comparison.Covers() {
		return comparison, refused(ReasonPrivilegesMissing, comparison.Lines())
	}
	return comparison, nil
}

func (r *runner) accountPresent(ctx context.Context, account string) (bool, []string, error) {
	result, err := r.run(ctx, []string{getentPath, "passwd", account}, nil)
	if err != nil {
		return false, nil, err
	}
	if result.ExitCode != 0 {
		return false, nil, nil
	}
	return true, strings.Split(strings.TrimSpace(result.Stdout), ":"), nil
}

func (r *runner) groupPresent(ctx context.Context, group string) (bool, string, error) {
	result, err := r.run(ctx, []string{getentPath, "group", group}, nil)
	if err != nil {
		return false, "", err
	}
	if result.ExitCode != 0 {
		return false, "", nil
	}
	fields := strings.Split(strings.TrimSpace(result.Stdout), ":")
	if len(fields) < 3 {
		return false, "", nil
	}
	return true, fields[2], nil
}

func (r *runner) records(ctx context.Context, database string) ([][]string, error) {
	result, err := r.run(ctx, []string{getentPath, database}, nil)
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

func (r *runner) pathState(ctx context.Context, path string) (string, bool, error) {
	result, err := r.run(ctx, []string{statPath, "-c", statFormat, path}, nil)
	if err != nil {
		return "", false, err
	}
	if result.ExitCode != 0 {
		return "", false, nil
	}
	return strings.TrimSpace(result.Stdout), true, nil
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

func (r *runner) dataPathGate(ctx context.Context, placement Placement) *outcome {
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
		return &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonMountAbsent,
			observed:    effect.StateAbsent,
			stop:        true,
		}
	}

	result, err := r.run(ctx, []string{findmntPath, "--real", "-n", "-o", "TARGET", "--target", choice.Path}, nil)
	if err != nil {
		return &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalCommandFailed,
			reason:      ReasonCommandFailed,
			stop:        true,
		}
	}
	target := strings.TrimSpace(result.Stdout)
	if result.ExitCode != 0 || target == "" {
		return &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonDataPathAbsent,
			observed:    effect.StateAbsent,
			stop:        true,
		}
	}
	if target != choice.MountPoint {
		return &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonMountAbsent,
			observed:    effect.StateAbsent,
			stop:        true,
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

func (r *runner) accounts(ctx context.Context, placement Placement) outcome {
	principalA := r.manifest.Principals[privilege.PrincipalA]
	present, _, err := r.accountPresent(ctx, principalA.Account)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if !present {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonPrincipalAAbsent,
			observed:    effect.StateAbsent,
			stop:        true,
		}
	}

	if refusal := r.dataPathGate(ctx, placement); refusal != nil {
		return *refusal
	}

	groupPresent, groupID, err := r.groupPresent(ctx, placement.Group)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	accountPresent, fields, err := r.accountPresent(ctx, placement.Account)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}

	if accountPresent {
		if !groupPresent || len(fields) < 7 || fields[3] != groupID || fields[5] != placement.Home || fields[6] != entry.NologinShell {
			return outcome{
				outcome:     effect.OutcomeFailed,
				refusalKind: effect.RefusalWrongTargetState,
				reason:      ReasonAccountConflict,
				observed:    effect.StatePresent,
				stop:        true,
			}
		}
		if reason, err := r.identityConflict(ctx, placement); err != nil {
			return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		} else if reason != "" {
			return outcome{
				outcome:     effect.OutcomeFailed,
				refusalKind: effect.RefusalWrongTargetState,
				reason:      reason,
				observed:    effect.StatePresent,
				stop:        true,
			}
		}
		return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent}
	}

	if !groupPresent {
		if _, refusal := r.privileged(ctx, entry.Entry{
			Command:   entry.GroupaddPath,
			Arguments: []string{"--system", placement.Group},
		}); refusal != nil {
			return *refusal
		}
	}
	if _, refusal := r.privileged(ctx, entry.Entry{
		Command: entry.UseraddPath,
		Arguments: []string{
			"--system", "--no-create-home", "--gid", placement.Group,
			"--home-dir", placement.Home, "--shell", entry.NologinShell, placement.Account,
		},
	}); refusal != nil {
		return *refusal
	}

	accountPresent, _, err = r.accountPresent(ctx, placement.Account)
	if err != nil || !accountPresent {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonStateConflict,
			observed:    effect.StateAbsent,
			stop:        true,
		}
	}
	if reason, err := r.identityConflict(ctx, placement); err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	} else if reason != "" {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      reason,
			observed:    effect.StatePresent,
			stop:        true,
		}
	}

	if placement.HomeRequired {
		home := privilege.HomeEntry(placement.Account, placement.Group, placement.Home)
		if _, refusal := r.privileged(ctx, home); refusal != nil {
			return *refusal
		}
		state, present, err := r.pathState(ctx, placement.Home)
		if err != nil || !present || state != privilege.DirectoryState(privilege.HomePlacement(placement.Account, placement.Group)) {
			return outcome{
				outcome:     effect.OutcomeFailed,
				refusalKind: effect.RefusalWrongTargetState,
				reason:      ReasonStateConflict,
				observed:    effect.StateAbsent,
				stop:        true,
			}
		}
	}
	return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent}
}

func (r *runner) homes(ctx context.Context, placement Placement) outcome {
	declared := privilege.DirectoryState(privilege.HomePlacement(placement.Account, placement.Group))

	state, present, err := r.pathState(ctx, placement.Home)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if !present {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonHomeAbsent,
			observed:    effect.StateAbsent,
			stop:        true,
		}
	}
	if state != declared {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonPathConflict,
			observed:    effect.StatePresent,
			stop:        true,
		}
	}
	return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent}
}

func (r *runner) paths(ctx context.Context, placement Placement) outcome {
	for _, root := range placement.PathRoots {
		base, declared := r.manifest.Roots.Get(root)
		if !declared {
			continue
		}
		path := base + "/" + placement.ID
		placementOf := privilege.PlacementOf(root, placement.Account, placement.Group)
		expected := privilege.DirectoryState(placementOf)

		state, present, err := r.pathState(ctx, path)
		if err != nil {
			return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		}
		if present {
			if state != expected {
				return outcome{
					outcome:     effect.OutcomeFailed,
					refusalKind: effect.RefusalWrongTargetState,
					reason:      ReasonPathConflict,
					observed:    effect.StatePresent,
					stop:        true,
				}
			}
			continue
		}

		if _, refusal := r.privileged(ctx, privilege.DirectoryEntry(placementOf, path)); refusal != nil {
			return *refusal
		}
		state, present, err = r.pathState(ctx, path)
		if err != nil || !present || state != expected {
			return outcome{
				outcome:     effect.OutcomeFailed,
				refusalKind: effect.RefusalWrongTargetState,
				reason:      ReasonStateConflict,
				observed:    effect.StateAbsent,
				stop:        true,
			}
		}
	}
	return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent}
}

func (s *Service) execute(ctx context.Context, session *runner, input RunInput, claimed attempt.ManagedClaimed) (outcome, Placement) {
	var result outcome
	placement, declared := session.placementOf(claimed)
	decided := false
	if _, refusal := session.listing(ctx); refusal != nil {
		result = *refusal
		decided = true
	}

	if !decided && !declared {
		result = outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonEntryNotEmitted,
			stop:        true,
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
			result = outcome{
				outcome:     effect.OutcomeFailed,
				refusalKind: effect.RefusalWrongTargetState,
				reason:      ReasonEntryNotEmitted,
				stop:        true,
			}
		}
	}

	result.probe = claimed.Probe
	if result.refusalKind != "" {
		result.operation = claimed.Step
	}
	if result.missing == nil {
		result.missing = []string{}
	}

	decision, err := s.attempts.Result(ctx, attempt.ResultInput{
		AgentID:           attempt.HolderManager,
		AttemptID:         claimed.AttemptID,
		Fence:             claimed.Fence,
		Outcome:           result.outcome,
		RefusalKind:       result.refusalKind,
		Probe:             result.probe,
		ObservedState:     result.observed,
		MissingPrivileges: result.missing,
		Operation:         result.operation,
		Command:           result.command,
		MissingList:       result.missingList,
		CorrelationID:     input.CorrelationID,
		Source:            attempt.SourceManager,
		Reason:            result.reason,
	})
	if err != nil {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalCommandFailed,
			reason:      ReasonCommandFailed,
			probe:       claimed.Probe,
			missing:     []string{},
			stop:        true,
		}, placement
	}
	if !decision.Accepted {
		result.stop = true
		result.reason = decision.Reason
	}
	return result, placement
}

func failed(reason, refusalKind string) outcome {
	return outcome{
		outcome:     effect.OutcomeFailed,
		refusalKind: refusalKind,
		reason:      reason,
		stop:        true,
	}
}
