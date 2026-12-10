package configuration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	KindRestart = operation.Kind(KindRestartName)

	KindRestartName = "configuration_restart"

	ReasonChangeNotDistributed   = "change_not_distributed"
	ReasonDistributionRefused    = "distribution_refused"
	ReasonDestinationNotDeclared = "destination_not_declared"
	ReasonTargetUnbound          = "target_unbound"
	ReasonHostsUnavailable       = "hosts_unavailable"
	ReasonEffectiveUnreadable    = "effective_unreadable"
	ReasonHostNotPlaced          = "host_not_placed"

	OperationPlacement = "configuration_placement"

	stepRestart = "restart"

	upsertDesired = `INSERT INTO configuration_instance_state (cluster_name, definition_id, definition_major, role, instance, host_id, version, desired, distributed, effective, report, pending_restart, change_id, distribute_operation, restart_operation, evidence_digest, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (cluster_name, definition_id, definition_major, role, instance)
DO UPDATE SET host_id = EXCLUDED.host_id, version = EXCLUDED.version, desired = EXCLUDED.desired, change_id = EXCLUDED.change_id, distribute_operation = EXCLUDED.distribute_operation, updated_at = EXCLUDED.updated_at`

	upsertDesiredMySQL = `INSERT INTO configuration_instance_state (cluster_name, definition_id, definition_major, role, instance, host_id, version, desired, distributed, effective, report, pending_restart, change_id, distribute_operation, restart_operation, evidence_digest, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE host_id = VALUES(host_id), version = VALUES(version), desired = VALUES(desired), change_id = VALUES(change_id), distribute_operation = VALUES(distribute_operation), updated_at = VALUES(updated_at)`

	refSeparator    = "/"
	intentSucceeded = attempt.IntentCompleted
	catPath         = "/usr/bin/cat"
	maxDistribute   = 64
	restartedState  = "restarted"
)

type DistributeInput struct {
	Cluster       string
	Definition    string
	Role          string
	Version       int
	Actor         string
	Effective     string
	CorrelationID string
}

type RestartInput struct {
	DistributeInput
	IdempotencyKey string
}

type StepReport struct {
	Step           string   `json:"step"`
	TargetRef      string   `json:"target_ref"`
	Outcome        string   `json:"outcome"`
	RefusalKind    string   `json:"refusal_kind"`
	Reason         string   `json:"reason"`
	Probe          string   `json:"probe"`
	ObservedState  string   `json:"observed_state"`
	EvidenceDigest string   `json:"evidence_digest"`
	Missing        []string `json:"missing_privileges"`
}

type Distribution struct {
	OperationID    string       `json:"operation_id"`
	ChangeID       string       `json:"change_id"`
	Version        int          `json:"version"`
	PendingRestart bool         `json:"pending_restart"`
	RestartID      string       `json:"restart_operation_id"`
	Steps          []StepReport `json:"steps"`
	Refused        string       `json:"refused"`
	States         States       `json:"states"`
}

type Restart struct {
	OperationID string `json:"operation_id"`
	Pending     bool   `json:"pending_restart"`
	States      States `json:"states"`
}

type session struct {
	service *Service
	host    inventory.Host
	target  adapter.Target
}

type distributedState struct {
	instance    string
	host        string
	hostID      string
	distributed map[string]string
	observed    map[string]string
	effective   map[string]string
	report      string
	evidence    string
}

func (s *Service) Distribute(ctx context.Context, input DistributeInput) (Distribution, error) {
	if s.attempts == nil || s.manifest == nil || s.operations == nil {
		return Distribution{}, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonOperationUnavailable})
	}
	change, err := s.Change(ctx, input.Cluster, input.Definition, input.Role, input.Version)
	if err != nil {
		return Distribution{}, err
	}
	if drift, open, err := s.openDrift(ctx, input.Cluster, change.Definition, change.Role); err != nil {
		return Distribution{}, err
	} else if open {
		return Distribution{}, &Refusal{
			Reason:   ReasonDriftPending,
			Role:     change.Role,
			Instance: drift.Instance,
			Key:      drift.Path,
			Params:   map[string]string{"drift": drift.DriftID},
		}
	}
	recorded, err := s.operations.Get(ctx, input.Cluster, change.OperationID)
	if err != nil {
		return Distribution{}, api.Deny(api.CodeNotFound, map[string]string{"reason": ReasonOperationUnavailable})
	}

	files := filesByInstance(change.Files)
	hosts, err := s.hosts(ctx, input.Cluster, change.Files)
	if err != nil {
		return Distribution{}, err
	}
	sessions, err := s.sessions(ctx, hosts, TargetRequest{
		Cluster:       input.Cluster,
		Operation:     placementLabel(),
		Actor:         input.Actor,
		Effective:     input.Effective,
		CorrelationID: input.CorrelationID,
	})
	if err != nil {
		return Distribution{}, err
	}

	report := Distribution{OperationID: change.OperationID, ChangeID: change.ChangeID, Version: change.Version, Steps: []StepReport{}}
	names := make([]string, 0, len(hosts))
	for name := range hosts {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		for range maxDistribute {
			claimed, err := s.attempts.ClaimManaged(ctx, attempt.ManagedClaimInput{
				Holder:      attempt.HolderManager,
				Host:        name,
				OperationID: recorded.ID,
			})
			if err != nil {
				return Distribution{}, err
			}
			if !claimed.HasWork {
				break
			}
			step, refusal := s.distribute(ctx, sessions[name], change, claimed, files[claimed.Instance], input.CorrelationID)
			report.Steps = append(report.Steps, step)
			if refusal != "" {
				report.Refused = refusal
				return s.settled(ctx, input, report)
			}
		}
	}

	restarted, err := s.submitRestart(ctx, input)
	if err != nil {
		return Distribution{}, err
	}
	report.RestartID = restarted
	return s.settled(ctx, input, report)
}

func (s *Service) Restart(ctx context.Context, input RestartInput) (Restart, error) {
	if s.attempts == nil || s.manifest == nil || s.operations == nil {
		return Restart{}, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonOperationUnavailable})
	}
	change, err := s.Change(ctx, input.Cluster, input.Definition, input.Role, input.Version)
	if err != nil {
		return Restart{}, err
	}
	if strings.TrimSpace(input.IdempotencyKey) == "" {
		return Restart{}, &Refusal{Reason: ReasonIdempotencyKeyRequired}
	}
	states, err := s.States(ctx, input.Cluster, input.Definition, input.Role)
	if err != nil {
		return Restart{}, err
	}
	instances := make([]Instance, 0, len(states.Instances))
	for _, state := range states.Instances {
		if len(state.Distributed) == 0 {
			return Restart{}, &Refusal{Reason: ReasonChangeNotDistributed, Role: input.Role, Instance: state.Instance}
		}
		instances = append(instances, Instance{Instance: state.Instance, Host: state.Host})
	}

	submitted, err := s.operations.Submit(ctx, operation.Submission{
		Scope:          input.Cluster,
		IdempotencyKey: input.IdempotencyKey,
		Kind:           KindRestart,
		Plan:           RestartPlan(input.Role, instances),
		Actor:          input.Actor,
		Effective:      input.Effective,
		CorrelationID:  input.CorrelationID,
	})
	if err != nil {
		return Restart{}, err
	}
	if err := s.recordRestartOperation(ctx, change, submitted.Operation.ID); err != nil {
		return Restart{}, err
	}
	after, err := s.States(ctx, input.Cluster, input.Definition, input.Role)
	if err != nil {
		return Restart{}, err
	}
	return Restart{OperationID: submitted.Operation.ID, Pending: after.PendingRestart, States: after}, nil
}

func RestartPlan(role string, instances []Instance) operation.Plan {
	targets := make([]operation.Target, 0, len(instances))
	for _, instance := range instances {
		targets = append(targets, operation.Target{
			Ref:          role + refSeparator + instance.Host + refSeparator + instance.Instance,
			DesiredState: restartedState,
			Probe:        effect.ProbeUnitActive,
			EffectClass:  operation.EffectObserveFirst,
		})
	}
	return operation.Plan{Steps: []operation.Step{{Name: stepRestart, Targets: targets}}}
}

func (s *Service) submitRestart(ctx context.Context, input DistributeInput) (string, error) {
	change, err := s.Change(ctx, input.Cluster, input.Definition, input.Role, input.Version)
	if err != nil {
		return "", err
	}
	states, err := s.States(ctx, input.Cluster, input.Definition, input.Role)
	if err != nil {
		return "", err
	}
	instances := make([]Instance, 0, len(states.Instances))
	for _, state := range states.Instances {
		instances = append(instances, Instance{Instance: state.Instance, Host: state.Host})
	}
	submitted, err := s.operations.Submit(ctx, operation.Submission{
		Scope:          input.Cluster,
		IdempotencyKey: fmt.Sprintf("configuration-restart-%s-%d", change.ChangeID, change.Version),
		Kind:           KindRestart,
		Plan:           RestartPlan(input.Role, instances),
		Actor:          input.Actor,
		Effective:      input.Effective,
		CorrelationID:  input.CorrelationID,
	})
	if err != nil {
		return "", err
	}
	if err := s.recordRestartOperation(ctx, change, submitted.Operation.ID); err != nil {
		return "", err
	}
	return submitted.Operation.ID, nil
}

func (s *Service) settled(ctx context.Context, input DistributeInput, report Distribution) (Distribution, error) {
	states, err := s.States(ctx, input.Cluster, input.Definition, input.Role)
	if err != nil {
		return Distribution{}, err
	}
	report.States = states
	report.PendingRestart = states.PendingRestart
	return report, nil
}

func (s *Service) distribute(ctx context.Context, session *session, change Change, claimed attempt.ManagedClaimed, files []RenderedFile, correlationID string) (StepReport, string) {
	step := StepReport{Step: claimed.Step, TargetRef: claimed.TargetRef, Probe: claimed.Probe, Missing: []string{}}
	state, refusal := session.distribute(ctx, change, claimed.Instance, files)

	input := attempt.ResultInput{
		AgentID:       attempt.HolderManager,
		AttemptID:     claimed.AttemptID,
		Fence:         claimed.Fence,
		CorrelationID: correlationID,
		Source:        attempt.SourceManager,
		Probe:         claimed.Probe,
	}
	refused := ""
	if refusal != nil {
		step.Outcome = effect.OutcomeFailed
		step.RefusalKind = refusal.RefusalKind
		step.Reason = refusal.Reason
		step.Missing = refusal.Missing
		refused = refusal.Reason
		input.Outcome = effect.OutcomeFailed
		input.RefusalKind = refusal.RefusalKind
		input.Reason = refusal.Reason
		input.Operation = claimed.Step
		input.Command = refusal.Command
		if refused == ReasonDistributionRefused {
			input.Operation = claimed.Instance
		}
	} else {
		step.Outcome = effect.OutcomeObserved
		step.ObservedState = effect.StatePresent
		step.EvidenceDigest = state.evidence
		input.Outcome = effect.OutcomeObserved
		input.ObservedState = effect.StatePresent
		input.Observation = &observation.Observation{
			Operation:      string(adapter.OperationConfigure),
			Probe:          claimed.Probe,
			ObservedState:  effect.StatePresent,
			Satisfies:      true,
			EvidenceDigest: state.evidence,
		}
	}

	decision, err := s.attempts.Result(ctx, input)
	if err != nil {
		step.RefusalKind = effect.RefusalCommandFailed
		step.Reason = err.Error()
		return step, step.Reason
	}
	if !decision.Accepted {
		return step, decision.Reason
	}
	if refusal != nil {
		return step, refused
	}
	if err := s.recordDistributed(ctx, change, state); err != nil {
		return step, err.Error()
	}
	return step, ""
}

func (r *session) distribute(ctx context.Context, change Change, instance string, files []RenderedFile) (distributedState, *steprun.Result) {
	distributed := map[string]string{}
	observed := map[string]string{}
	for _, file := range files {
		reading, refusal := r.place(ctx, change.Definition, change.Role, file)
		if refusal != nil {
			return distributedState{}, refusal
		}
		distributed[file.Path] = file.Digest
		observed[file.Path] = reading
	}

	report := ReportNone
	if _, found := r.service.probe(change.Definition, change.Role); found && r.service.observation != nil {
		report = ReportUnsatisfied
		reading, err := r.service.observation(ctx, definition.Identity{ID: change.Definition, Major: change.DefinitionMajor}, change.Definition, change.Role, instance, r.host)
		if err == nil && reading.Satisfies {
			report = ReportSatisfied
		}
	}
	return distributedState{
		instance:    instance,
		host:        r.host.DNSName,
		hostID:      r.host.HostID,
		distributed: distributed,
		observed:    observed,
		effective:   effectiveOf(observed, report, true),
		report:      report,
		evidence:    digestOf(digestDigests(distributed) + digestDigests(observed)),
	}, nil
}

func (r *session) place(ctx context.Context, definitionID string, role string, file RenderedFile) (string, *steprun.Result) {
	placement, refusal := r.service.placementOf(definitionID, role, file)
	if refusal != nil {
		return "", refusal
	}
	directory := placement.DirectoryEntry()
	if refused := r.run(ctx, directory.Argv(), nil); refused != nil {
		return "", refused
	}
	staged := placement.StagingEntry()
	if refused := r.run(ctx, staged.Argv(), []byte(file.Content)); refused != nil {
		return "", refused
	}
	installed := placement.InstallEntry()
	if refused := r.run(ctx, installed.Argv(), nil); refused != nil {
		return "", refused
	}
	return r.observe(ctx, file.Path)
}

func (r *session) run(ctx context.Context, argv []string, stdin []byte) *steprun.Result {
	result, err := r.target.Run(ctx, argv, stdin)
	if err != nil {
		var refused *adapter.PolicyRefusal
		if errors.As(err, &refused) {
			return &steprun.Result{
				Outcome:     effect.OutcomeFailed,
				RefusalKind: effect.RefusalPolicyRefused,
				Reason:      steprun.ReasonPrivilegesMissing,
				Missing:     []string{refused.Command},
				Command:     refused.Command,
				MissingList: refused.List,
			}
		}
		return &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalCommandFailed,
			Reason:      ReasonDistributionRefused,
			Missing:     []string{},
			Command:     strings.Join(argv, " "),
		}
	}
	if result.ExitCode != 0 {
		return &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalCommandFailed,
			Reason:      ReasonDistributionRefused,
			Missing:     []string{},
			Command:     strings.Join(argv, " "),
		}
	}
	return nil
}

func (r *session) observe(ctx context.Context, path string) (string, *steprun.Result) {
	read, err := r.target.Run(ctx, []string{catPath, path}, nil)
	if err != nil || read.ExitCode != 0 {
		return "", &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonEffectiveUnreadable,
			Probe:       effect.ProbePathPresent,
			Observed:    effect.StateAbsent,
			Missing:     []string{},
		}
	}
	return digestOf(read.Stdout), nil
}

func (s *Service) probe(definitionID, role string) (string, bool) {
	loaded, err := s.definitions.Select(definition.Identity{ID: definitionID, Major: definition.SupportedMajor})
	if err != nil {
		return "", false
	}
	declared, found := loaded.Role(role)
	if !found {
		return "", false
	}
	return declared.Configuration.EffectiveProbe, strings.TrimSpace(declared.Configuration.EffectiveProbe) != ""
}

func (s *Service) recordDistributed(ctx context.Context, change Change, state distributedState) error {
	distributed, err := encodeDigests(state.distributed)
	if err != nil {
		return err
	}
	effective, err := encodeDigests(state.effective)
	if err != nil {
		return err
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := s.recordDistributedState(ctx, tx, change, state, distributed, effective); err != nil {
			return err
		}
		return s.recordDrift(ctx, tx, observedInstance{
			cluster:         change.Cluster,
			definition:      change.Definition,
			definitionMajor: change.DefinitionMajor,
			role:            change.Role,
			instance:        state.instance,
			host:            state.host,
			hostID:          state.hostID,
			version:         change.Version,
			changeID:        change.ChangeID,
			expected:        state.distributed,
			observed:        state.observed,
		})
	})
}

func (s *Service) recordDistributedState(ctx context.Context, tx *sql.Tx, change Change, state distributedState, distributed, effective string) error {
	update := store.Bind(s.engine, `UPDATE configuration_instance_state
SET distributed = ?, effective = ?, report = ?, pending_restart = ?, distribute_operation = ?, evidence_digest = ?, updated_at = ?
WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ? AND instance = ?`)
	if _, err := tx.ExecContext(ctx, update,
		distributed, effective, state.report, true, change.OperationID, state.evidence, s.now().UTC(),
		change.Cluster, change.Definition, change.DefinitionMajor, change.Role, state.instance,
	); err != nil {
		return fmt.Errorf("configuration: cannot record the distributed state: %w", err)
	}
	return nil
}

func (s *Service) hosts(ctx context.Context, cluster string, files []RenderedFile) (map[string]inventory.Host, error) {
	if s.inventory == nil {
		return nil, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonHostsUnavailable})
	}
	placed, err := s.inventory.ListHosts(ctx, cluster)
	if err != nil {
		return nil, err
	}
	hosts := map[string]inventory.Host{}
	for _, file := range files {
		for _, host := range placed {
			if host.DNSName == file.Host {
				hosts[host.DNSName] = host
			}
		}
		if _, found := hosts[file.Host]; !found {
			return nil, api.Deny(api.CodePreconditionFailed, map[string]string{"reason": ReasonHostNotPlaced, "host": file.Host})
		}
	}
	return hosts, nil
}

func (s *Service) sessions(ctx context.Context, hosts map[string]inventory.Host, acting TargetRequest) (map[string]*session, error) {
	if s.target == nil {
		return nil, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonTargetUnbound})
	}
	opened := map[string]*session{}
	for name, host := range hosts {
		request := acting
		request.Host = host
		target, err := s.target(ctx, request)
		if err != nil {
			return nil, err
		}
		if target == nil {
			return nil, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonTargetUnbound, "host": host.DNSName})
		}
		opened[name] = &session{service: s, host: host, target: target}
	}
	return opened, nil
}

func (s *Service) placementOf(definitionID, role string, file RenderedFile) (privilege.Placement, *steprun.Result) {
	declared, found := s.manifest.ConfigurationFile(definitionID, role, file.Path)
	if !found || declared.Mode != file.Mode || declared.Owner != file.Owner || declared.Group != file.Group {
		return privilege.Placement{}, &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonDestinationNotDeclared,
			Missing:     []string{},
			Command:     file.Path,
		}
	}
	return privilege.PlacementOf(*s.manifest, definitionID, role, declared), nil
}

func filesByInstance(files []RenderedFile) map[string][]RenderedFile {
	grouped := map[string][]RenderedFile{}
	for _, file := range files {
		grouped[file.Instance] = append(grouped[file.Instance], file)
	}
	for instance := range grouped {
		sort.Slice(grouped[instance], func(first, second int) bool {
			return grouped[instance][first].Path < grouped[instance][second].Path
		})
	}
	return grouped
}
