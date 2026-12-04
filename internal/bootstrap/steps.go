package bootstrap

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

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

var privilegeRefusals = []string{
	"not allowed",
	"a password is required",
	"is not in the sudoers file",
	"may not run sudo",
	"no tty present",
}

type outcome struct {
	outcome     string
	refusalKind string
	reason      string
	probe       string
	observed    string
	missing     []string
	stop        bool
}

type runner struct {
	route        Route
	list         privilege.List
	manifest     rolemanifest.Manifest
	principal    api.Principal
	cluster      string
	host         inventory.Host
	inventory    *inventory.Service
	poll         time.Duration
	wait         time.Duration
	now          func() time.Time
	trust        string
	roleSource   []byte
	schemaSource []byte
}

func (r *runner) run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	return r.route.Run(ctx, argv, stdin)
}

func (r *runner) privileged(ctx context.Context, command entry.Entry) (sshroute.Result, *outcome) {
	text := command.Text()
	if !r.list.Admits(text) {
		return sshroute.Result{}, &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      ReasonEntryNotEmitted,
			missing:     []string{text},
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
	if refusedByPrivilege(result.Stderr) {
		refusal.refusalKind = effect.RefusalPolicyRefused
		refusal.reason = ReasonPrivilegesMissing
		refusal.missing = []string{text}
	}
	return result, refusal
}

func RefusedByPrivilege(stderr string) bool {
	return refusedByPrivilege(stderr)
}

func refusedByPrivilege(stderr string) bool {
	lowered := strings.ToLower(stderr)
	for _, phrase := range privilegeRefusals {
		if strings.Contains(lowered, phrase) {
			return true
		}
	}
	return false
}

func (r *runner) listing(ctx context.Context) (privilege.Comparison, *outcome) {
	result, err := r.run(ctx, []string{entry.SudoPath, entry.NonInteractive, listingArgv}, nil)
	if err != nil {
		return privilege.Comparison{}, &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      ReasonListingRefused,
			stop:        true,
		}
	}
	if result.ExitCode != 0 {
		return privilege.Comparison{}, &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      ReasonListingRefused,
			stop:        true,
		}
	}

	effective, err := sudoers.ParseListing(result.Stdout)
	if err != nil {
		return privilege.Comparison{}, &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      ReasonListingRefused,
			stop:        true,
		}
	}

	comparison := privilege.Compare(r.list.Account, requiredEntries(r.manifest), effective)
	if !comparison.Covers() {
		return comparison, &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      ReasonPrivilegesMissing,
			missing:     comparison.Lines(),
			stop:        true,
		}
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
	fields := strings.Split(strings.TrimSpace(result.Stdout), ":")
	return true, fields, nil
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

func (r *runner) unitLoaded(ctx context.Context, unit string) (bool, error) {
	result, err := r.run(ctx, []string{entry.SystemctlPath, "show", unit, "--property=LoadState"}, nil)
	if err != nil {
		return false, err
	}
	return result.ExitCode == 0 && strings.Contains(result.Stdout, loadState), nil
}

func (r *runner) stage(ctx context.Context, name string, content []byte) *outcome {
	path := stagingPath(r.manifest, name)
	if _, err := r.run(ctx, []string{ddPath, "of=" + path, "status=none"}, content); err != nil {
		return &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalCommandFailed,
			reason:      ReasonCommandFailed,
			stop:        true,
		}
	}
	return nil
}

func (r *runner) place(ctx context.Context, name string) *outcome {
	placement, declared := placementOf(r.manifest, name)
	if !declared {
		return &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      ReasonEntryNotEmitted,
			stop:        true,
		}
	}
	owner := ownerOf(r.manifest, placement.Principal)
	command := entry.Entry{
		Command: entry.InstallPath,
		Arguments: []string{
			"-m", placement.Mode, "-o", owner.Account, "-g", owner.Group,
			stagingPath(r.manifest, name), placement.Destination,
		},
	}
	if _, refusal := r.privileged(ctx, command); refusal != nil {
		return refusal
	}

	state, present, err := r.pathState(ctx, placement.Destination)
	if err != nil || !present || state != owner.Account+":"+owner.Group+":"+trimMode(placement.Mode) {
		return &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonStateConflict,
			probe:       effect.ProbePathPresent,
			observed:    effect.StateAbsent,
			stop:        true,
		}
	}
	return nil
}

func trimMode(mode string) string {
	return strings.TrimLeft(mode, "0")
}

func (s *Service) execute(ctx context.Context, session *runner, input RunInput, claimed attempt.ManagedClaimed, checked *bool) outcome {
	var result outcome
	decided := false
	if !*checked {
		*checked = true
		if _, refusal := session.listing(ctx); refusal != nil {
			result = *refusal
			decided = true
		}
	}

	if !decided {
		switch claimed.Instance {
		case StepPrincipals:
			result = session.principals(ctx)
		case StepDirectories:
			result = session.directories(ctx)
		case StepAgentPackage:
			result = session.agentPackage(ctx)
		case StepAgentConfiguration:
			result = session.agentConfiguration(ctx)
		case StepEnrollment:
			result = session.enrollment(ctx)
		default:
			result = outcome{
				outcome:     effect.OutcomeFailed,
				refusalKind: effect.RefusalPolicyRefused,
				reason:      ReasonEntryNotEmitted,
				stop:        true,
			}
		}
	}

	result.probe = claimed.Probe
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
		}
	}
	if !decision.Accepted {
		result.stop = true
		result.reason = decision.Reason
	}
	return result
}

func (r *runner) principals(ctx context.Context) outcome {
	principalA := ownerOf(r.manifest, privilege.PrincipalA)
	principalB := ownerOf(r.manifest, privilege.PrincipalB)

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

	groupPresent, groupID, err := r.groupPresent(ctx, principalB.Group)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}

	accountPresent, fields, err := r.accountPresent(ctx, principalB.Account)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if accountPresent {
		if len(fields) < 7 || (groupPresent && fields[3] != groupID) || fields[6] != entry.NologinShell {
			return outcome{
				outcome:     effect.OutcomeFailed,
				refusalKind: effect.RefusalWrongTargetState,
				reason:      ReasonAccountConflict,
				observed:    effect.StatePresent,
				stop:        true,
			}
		}
		return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent}
	}

	if !groupPresent {
		if _, refusal := r.privileged(ctx, entry.Entry{
			Command:   entry.GroupaddPath,
			Arguments: []string{"--system", principalB.Group},
		}); refusal != nil {
			return *refusal
		}
	}
	if _, refusal := r.privileged(ctx, entry.Entry{
		Command: entry.UseraddPath,
		Arguments: []string{
			"--system", "--no-create-home", "--gid", principalB.Group,
			"--home-dir", principalB.Home, "--shell", entry.NologinShell, principalB.Account,
		},
	}); refusal != nil {
		return *refusal
	}

	present, _, err = r.accountPresent(ctx, principalB.Account)
	if err != nil || !present {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonStateConflict,
			observed:    effect.StateAbsent,
			stop:        true,
		}
	}
	return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent}
}

func (r *runner) directories(ctx context.Context) outcome {
	directories := append([]rolemanifest.BootstrapDirectory{r.manifest.Bootstrap.Staging}, r.manifest.Bootstrap.Directories...)
	for _, directory := range directories {
		owner := ownerOf(r.manifest, directory.Principal)
		declared := owner.Account + ":" + owner.Group + ":" + trimMode(directory.Mode)

		state, present, err := r.pathState(ctx, directory.Path)
		if err != nil {
			return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		}
		if present {
			if state != declared {
				return outcome{
					outcome:     effect.OutcomeFailed,
					refusalKind: effect.RefusalWrongTargetState,
					reason:      ReasonStateConflict,
					observed:    effect.StatePresent,
					stop:        true,
				}
			}
			continue
		}

		if _, refusal := r.privileged(ctx, entry.Entry{
			Command: entry.InstallPath,
			Arguments: []string{
				"-d", "-m", directory.Mode, "-o", owner.Account, "-g", owner.Group, directory.Path,
			},
		}); refusal != nil {
			return *refusal
		}

		state, present, err = r.pathState(ctx, directory.Path)
		if err != nil || !present || state != declared {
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

func (r *runner) agentPackage(ctx context.Context) outcome {
	agent := r.manifest.Bootstrap.Agent

	loaded, err := r.unitLoaded(ctx, agent.EnrollmentUnit)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if !loaded {
		if _, refusal := r.privileged(ctx, entry.Entry{
			Command: entry.DnfPath,
			Arguments: []string{
				"-y", "--disablerepo=*", "--enablerepo=" + r.manifest.OfflineRepository, "install", agent.Package,
			},
		}); refusal != nil {
			return *refusal
		}
		loaded, err = r.unitLoaded(ctx, agent.EnrollmentUnit)
		if err != nil {
			return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		}
	}
	if !loaded {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonStateConflict,
			observed:    effect.StateAbsent,
			stop:        true,
		}
	}
	return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent}
}

func (r *runner) agentConfiguration(ctx context.Context) outcome {
	agent := r.manifest.Bootstrap.Agent

	staged := map[string][]byte{
		agent.Configuration:      r.configuration(),
		agent.TrustAnchor:        []byte(r.trust),
		agent.RoleManifest:       r.roleSource,
		agent.RoleManifestSchema: r.schemaSource,
	}
	for _, name := range []string{agent.Configuration, agent.TrustAnchor, agent.RoleManifest, agent.RoleManifestSchema} {
		if refusal := r.stage(ctx, name, staged[name]); refusal != nil {
			return *refusal
		}
		if refusal := r.place(ctx, name); refusal != nil {
			return *refusal
		}
	}
	return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent}
}

func (r *runner) configuration() []byte {
	agent := r.manifest.Bootstrap.Agent
	document := struct {
		Manager struct {
			Address string `yaml:"address"`
		} `yaml:"manager"`
		CAPath             string `yaml:"ca_path"`
		StateDir           string `yaml:"state_dir"`
		Hostname           string `yaml:"hostname"`
		SSHHostKey         string `yaml:"ssh_host_key"`
		RoleManifest       string `yaml:"role_manifest"`
		RoleManifestSchema string `yaml:"role_manifest_schema"`
	}{}
	document.Manager.Address = agent.ManagerAddress
	document.CAPath = destinationOf(r.manifest, agent.TrustAnchor)
	document.StateDir = agent.StateDirectory
	document.Hostname = r.host.DNSName
	document.SSHHostKey = agent.SSHHostKey
	document.RoleManifest = destinationOf(r.manifest, agent.RoleManifest)
	document.RoleManifestSchema = destinationOf(r.manifest, agent.RoleManifestSchema)

	encoded, err := yaml.Marshal(document)
	if err != nil {
		return nil
	}
	return encoded
}

func destinationOf(manifest rolemanifest.Manifest, name string) string {
	placement, declared := placementOf(manifest, name)
	if !declared {
		return ""
	}
	return placement.Destination
}

func (r *runner) enrollment(ctx context.Context) outcome {
	agent := r.manifest.Bootstrap.Agent

	enrolled, err := r.enrolled(ctx)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if enrolled {
		return outcome{outcome: effect.OutcomeObserved, observed: effect.StateEnrolled}
	}

	for issued := 0; issued < MaxEnrollmentTokens; issued++ {
		token, err := r.inventory.IssueEnrollmentToken(ctx, r.principal, r.cluster, r.host.HostID)
		if err != nil {
			return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		}

		if refusal := r.stage(ctx, agent.EnrollmentToken, []byte(token.Token+"\n")); refusal != nil {
			return *refusal
		}
		if refusal := r.place(ctx, agent.EnrollmentToken); refusal != nil {
			return *refusal
		}
		if _, refusal := r.privileged(ctx, entry.Systemctl("start", agent.EnrollmentUnit)); refusal != nil {
			return *refusal
		}

		deadline := r.now().Add(r.wait)
		for {
			enrolled, err = r.enrolled(ctx)
			if err != nil {
				return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
			}
			if enrolled {
				unit := agentUnit(r.manifest)
				if unit != "" {
					if _, refusal := r.privileged(ctx, entry.Systemctl("start", unit)); refusal != nil {
						return *refusal
					}
				}
				return outcome{outcome: effect.OutcomeObserved, observed: effect.StateEnrolled}
			}
			moment := r.now()
			if !moment.Before(token.ExpiresAt) {
				break
			}
			if !moment.Before(deadline) {
				return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePending}
			}
			select {
			case <-ctx.Done():
				return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
			case <-time.After(r.poll):
			}
		}
	}

	return outcome{
		outcome:     effect.OutcomeFailed,
		refusalKind: effect.RefusalWrongTargetState,
		reason:      ReasonEnrollmentTokens,
		observed:    effect.StatePending,
		stop:        true,
	}
}

func (r *runner) enrolled(ctx context.Context) (bool, error) {
	hosts, err := r.inventory.ListHosts(ctx, r.cluster)
	if err != nil {
		return false, err
	}
	for _, host := range hosts {
		if host.HostID == r.host.HostID {
			return host.State == inventory.StateEnrolled, nil
		}
	}
	return false, fmt.Errorf("bootstrap: the host %s left the inventory", r.host.HostID)
}

func failed(reason, refusalKind string) outcome {
	return outcome{
		outcome:     effect.OutcomeFailed,
		refusalKind: refusalKind,
		reason:      reason,
		stop:        true,
	}
}
