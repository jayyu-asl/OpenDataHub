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
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

type runner struct {
	steprun.Runner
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

func (r *runner) unitLoaded(ctx context.Context, unit string) (bool, error) {
	result, err := r.Run(ctx, []string{entry.SystemctlPath, "show", unit, "--property=LoadState"}, nil)
	if err != nil {
		return false, err
	}
	return result.ExitCode == 0 && strings.Contains(result.Stdout, loadState), nil
}

func (r *runner) stage(ctx context.Context, name string, content []byte) *steprun.Result {
	path := stagingPath(r.manifest, name)
	if _, err := r.Run(ctx, []string{ddPath, "of=" + path, "status=none"}, content); err != nil {
		return &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalCommandFailed,
			Reason:      ReasonCommandFailed,
			Stop:        true,
		}
	}
	return nil
}

func (r *runner) place(ctx context.Context, name string) *steprun.Result {
	placement, declared := placementOf(r.manifest, name)
	if !declared {
		return &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonEntryNotEmitted,
			Stop:        true,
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
	if _, refusal := r.Privileged(ctx, command); refusal != nil {
		return refusal
	}

	state, present, err := r.PathState(ctx, placement.Destination)
	if err != nil || !present || state != owner.Account+":"+owner.Group+":"+trimMode(placement.Mode) {
		return &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonStateConflict,
			Probe:       effect.ProbePathPresent,
			Observed:    effect.StateAbsent,
			Stop:        true,
		}
	}
	return nil
}

func trimMode(mode string) string {
	return strings.TrimLeft(mode, "0")
}

func (s *Service) execute(ctx context.Context, session *runner, input RunInput, claimed attempt.ManagedClaimed) steprun.Result {
	var result steprun.Result
	decided := false
	if _, refusal := session.Listing(ctx, requiredEntries(session.manifest)); refusal != nil {
		result = *refusal
		decided = true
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
		result.Operation = claimed.Instance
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
		}
	}
	if !decision.Accepted {
		result.Stop = true
		result.Reason = decision.Reason
	}
	return result
}

func (r *runner) principals(ctx context.Context) steprun.Result {
	principalA := ownerOf(r.manifest, privilege.PrincipalA)
	principalB := ownerOf(r.manifest, privilege.PrincipalB)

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

	groupPresent, groupID, err := r.GroupPresent(ctx, principalB.Group)
	if err != nil {
		return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}

	accountPresent, fields, err := r.AccountPresent(ctx, principalB.Account)
	if err != nil {
		return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if accountPresent {
		if len(fields) < 7 || (groupPresent && fields[3] != groupID) || fields[6] != entry.NologinShell {
			return steprun.Result{
				Outcome:     effect.OutcomeFailed,
				RefusalKind: effect.RefusalWrongTargetState,
				Reason:      ReasonAccountConflict,
				Observed:    effect.StatePresent,
				Stop:        true,
			}
		}
		return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent}
	}

	if !groupPresent {
		if _, refusal := r.Privileged(ctx, entry.Entry{
			Command:   entry.GroupaddPath,
			Arguments: []string{"--system", principalB.Group},
		}); refusal != nil {
			return *refusal
		}
	}
	if _, refusal := r.Privileged(ctx, entry.Entry{
		Command: entry.UseraddPath,
		Arguments: []string{
			"--system", "--no-create-home", "--gid", principalB.Group,
			"--home-dir", principalB.Home, "--shell", entry.NologinShell, principalB.Account,
		},
	}); refusal != nil {
		return *refusal
	}

	present, _, err = r.AccountPresent(ctx, principalB.Account)
	if err != nil || !present {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonStateConflict,
			Observed:    effect.StateAbsent,
			Stop:        true,
		}
	}
	return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent}
}

func (r *runner) directories(ctx context.Context) steprun.Result {
	for _, directory := range ownedDirectories(r.manifest) {
		owner := directory.Owner
		declared := owner.Account + ":" + owner.Group + ":" + trimMode(directory.Mode)

		state, present, err := r.PathState(ctx, directory.Path)
		if err != nil {
			return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		}
		if present {
			if state != declared {
				return steprun.Result{
					Outcome:     effect.OutcomeFailed,
					RefusalKind: effect.RefusalWrongTargetState,
					Reason:      ReasonStateConflict,
					Observed:    effect.StatePresent,
					Stop:        true,
				}
			}
			continue
		}

		if _, refusal := r.Privileged(ctx, entry.Entry{
			Command: entry.InstallPath,
			Arguments: []string{
				"-d", "-m", directory.Mode, "-o", owner.Account, "-g", owner.Group, directory.Path,
			},
		}); refusal != nil {
			return *refusal
		}

		state, present, err = r.PathState(ctx, directory.Path)
		if err != nil || !present || state != declared {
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

func (r *runner) agentPackage(ctx context.Context) steprun.Result {
	agent := r.manifest.Bootstrap.Agent

	loaded, err := r.unitLoaded(ctx, agent.EnrollmentUnit)
	if err != nil {
		return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if !loaded {
		if _, refusal := r.Privileged(ctx, entry.Entry{
			Command: entry.DnfPath,
			Arguments: []string{
				"-y", "--disablerepo=*", "--enablerepo=" + r.manifest.OfflineRepository, "install", agent.Package,
			},
		}); refusal != nil {
			return *refusal
		}
		loaded, err = r.unitLoaded(ctx, agent.EnrollmentUnit)
		if err != nil {
			return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		}
	}
	if !loaded {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonStateConflict,
			Observed:    effect.StateAbsent,
			Stop:        true,
		}
	}
	return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent}
}

func (r *runner) agentConfiguration(ctx context.Context) steprun.Result {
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
	return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent}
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

func (r *runner) enrollment(ctx context.Context) steprun.Result {
	agent := r.manifest.Bootstrap.Agent

	enrolled, err := r.enrolled(ctx)
	if err != nil {
		return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if enrolled {
		return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StateEnrolled}
	}

	for issued := 0; issued < MaxEnrollmentTokens; issued++ {
		token, err := r.inventory.IssueEnrollmentToken(ctx, r.principal, r.cluster, r.host.HostID)
		if err != nil {
			return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		}

		if refusal := r.stage(ctx, agent.EnrollmentToken, []byte(token.Token+"\n")); refusal != nil {
			return *refusal
		}
		if refusal := r.place(ctx, agent.EnrollmentToken); refusal != nil {
			return *refusal
		}
		if _, refusal := r.Privileged(ctx, entry.Systemctl("start", agent.EnrollmentUnit)); refusal != nil {
			return *refusal
		}

		deadline := r.now().Add(r.wait)
		for {
			enrolled, err = r.enrolled(ctx)
			if err != nil {
				return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
			}
			if enrolled {
				unit := agentUnit(r.manifest)
				if unit != "" {
					if _, refusal := r.Privileged(ctx, entry.Systemctl("start", unit)); refusal != nil {
						return *refusal
					}
				}
				return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StateEnrolled}
			}
			moment := r.now()
			if !moment.Before(token.ExpiresAt) {
				break
			}
			if !moment.Before(deadline) {
				return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePending}
			}
			select {
			case <-ctx.Done():
				return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
			case <-time.After(r.poll):
			}
		}
	}

	return steprun.Result{
		Outcome:     effect.OutcomeFailed,
		RefusalKind: effect.RefusalWrongTargetState,
		Reason:      ReasonEnrollmentTokens,
		Observed:    effect.StatePending,
		Stop:        true,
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
