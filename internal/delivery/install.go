package delivery

import (
	"context"
	"errors"
	"sort"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

const (
	catPath        = "/usr/bin/cat"
	disablerepoAll = "--disablerepo=*"
	enablerepo     = "--enablerepo="
	installVerb    = "install"
)

type SubmitInput struct {
	Cluster        string
	HostID         string
	IdempotencyKey string
	Actor          string
	Effective      string
	CorrelationID  string
}

type RunInput struct {
	Cluster       string
	HostID        string
	OperationID   string
	Actor         string
	Effective     string
	CorrelationID string
}

type StepReport struct {
	Step              string   `json:"step"`
	TargetRef         string   `json:"target_ref"`
	Outcome           string   `json:"outcome"`
	RefusalKind       string   `json:"refusal_kind"`
	Reason            string   `json:"reason"`
	Probe             string   `json:"probe"`
	ObservedState     string   `json:"observed_state"`
	MissingPrivileges []string `json:"missing_privileges"`
}

type RunReport struct {
	OperationID       string       `json:"operation_id"`
	Host              string       `json:"host"`
	State             string       `json:"state"`
	Steps             []StepReport `json:"steps"`
	Refused           string       `json:"refused"`
	MissingPrivileges []string     `json:"missing_privileges"`
	Unchanged         bool         `json:"unchanged"`
}

type session struct {
	service   *Service
	target    adapter.Target
	host      inventory.Host
	principal api.Principal
	cluster   string
	label     string
	unchanged bool
}

func TargetRef(host, step string) string {
	return servicePrefix + "/" + host + "/" + step
}

func (s *Service) Plan(host inventory.Host) operation.Plan {
	steps := []struct {
		name      string
		probe     string
		desired   string
		dependsOn []string
	}{
		{name: StepDocuments, probe: effect.ProbePathPresent, desired: effect.StatePresent},
		{name: StepPackages, probe: effect.ProbePackageInstalled, desired: effect.StatePresent, dependsOn: []string{StepDocuments}},
		{name: StepPayload, probe: effect.ProbePathPresent, desired: effect.StatePresent, dependsOn: []string{StepPackages}},
	}

	plan := operation.Plan{Steps: make([]operation.Step, 0, len(steps))}
	for _, step := range steps {
		plan.Steps = append(plan.Steps, operation.Step{
			Name:      step.name,
			DependsOn: step.dependsOn,
			Targets: []operation.Target{{
				Ref:          TargetRef(host.DNSName, step.name),
				DesiredState: step.desired,
				Probe:        step.probe,
				EffectClass:  operation.EffectNonRetryable,
			}},
		})
	}
	return plan
}

func (s *Service) Submit(ctx context.Context, input SubmitInput) (operation.Operation, error) {
	host, err := s.host(ctx, input.Cluster, input.HostID)
	if err != nil {
		return operation.Operation{}, err
	}

	result, err := s.operations.Submit(ctx, operation.Submission{
		Scope:          input.Cluster,
		IdempotencyKey: input.IdempotencyKey,
		Kind:           operation.Kind(Kind),
		Plan:           s.Plan(host),
		Actor:          input.Actor,
		Effective:      input.Effective,
		CorrelationID:  input.CorrelationID,
	})
	if err != nil {
		return operation.Operation{}, err
	}
	return result.Operation, nil
}

func (s *Service) Run(ctx context.Context, input RunInput) (RunReport, error) {
	host, err := s.host(ctx, input.Cluster, input.HostID)
	if err != nil {
		return RunReport{}, err
	}

	recorded, err := s.operations.Get(ctx, input.Cluster, input.OperationID)
	if err != nil {
		return RunReport{}, api.Deny(api.CodeNotFound, map[string]string{"reason": ReasonOperationNotFound})
	}
	if string(recorded.Kind) != Kind {
		return RunReport{}, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonOperationKind, "kind": string(recorded.Kind)})
	}
	if !s.plansFor(host, recorded.Plan) {
		return RunReport{}, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonOperationHost, "host": host.DNSName})
	}

	principal := api.Principal{Identity: input.Actor, Effective: input.Effective}
	run := &session{
		service:   s,
		target:    s.commandTarget(host, input.OperationID, principal, input.CorrelationID),
		host:      host,
		principal: principal,
		cluster:   input.Cluster,
		label:     input.OperationID,
		unchanged: true,
	}
	report := RunReport{OperationID: recorded.ID, Host: host.DNSName, Steps: []StepReport{}, MissingPrivileges: []string{}}

	for {
		claimed, err := s.attempts.ClaimManaged(ctx, attempt.ManagedClaimInput{
			Holder:      attempt.HolderManager,
			Host:        host.DNSName,
			OperationID: recorded.ID,
		})
		if err != nil {
			return RunReport{}, err
		}
		if !claimed.HasWork {
			break
		}

		result := run.execute(ctx, claimed.Instance)
		if result.RefusalKind != "" {
			result.Operation = claimed.Instance
		}
		step := StepReport{
			Step:              claimed.Instance,
			TargetRef:         claimed.TargetRef,
			Outcome:           result.Outcome,
			RefusalKind:       result.RefusalKind,
			Reason:            result.Reason,
			Probe:             claimed.Probe,
			ObservedState:     result.Observed,
			MissingPrivileges: result.Missing,
		}
		if step.MissingPrivileges == nil {
			step.MissingPrivileges = []string{}
		}
		report.Steps = append(report.Steps, step)
		report.MissingPrivileges = append(report.MissingPrivileges, result.Missing...)

		decision, err := s.attempts.Result(ctx, attempt.ResultInput{
			AgentID:           attempt.HolderManager,
			AttemptID:         claimed.AttemptID,
			Fence:             claimed.Fence,
			Outcome:           result.Outcome,
			RefusalKind:       result.RefusalKind,
			Probe:             claimed.Probe,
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
			return RunReport{}, err
		}
		if !decision.Accepted || result.Stop {
			report.Refused = result.Reason
			break
		}
	}

	after, err := s.operations.Get(ctx, input.Cluster, recorded.ID)
	if err != nil {
		return RunReport{}, err
	}
	report.State = after.State
	report.Unchanged = run.unchanged && report.Refused == ""
	return report, nil
}

func (s *Service) plansFor(host inventory.Host, plan operation.Plan) bool {
	declared := s.Plan(host)
	if len(plan.Steps) != len(declared.Steps) {
		return false
	}
	for index, step := range plan.Steps {
		if step.Name != declared.Steps[index].Name || len(step.Targets) != 1 {
			return false
		}
		if step.Targets[0].Ref != declared.Steps[index].Targets[0].Ref {
			return false
		}
	}
	return true
}

func (r *session) execute(ctx context.Context, step string) steprun.Result {
	switch step {
	case StepDocuments:
		return r.documents(ctx)
	case StepPackages:
		return r.packages(ctx)
	case StepPayload:
		return r.payload(ctx)
	}
	return steprun.Result{
		Outcome:     effect.OutcomeFailed,
		RefusalKind: effect.RefusalWrongTargetState,
		Reason:      ReasonEntryNotEmitted,
		Missing:     []string{},
		Stop:        true,
	}
}

func (r *session) documents(ctx context.Context) steprun.Result {
	service := r.service
	attribution := service.attribution(r.cluster, r.principal, "")

	local := []distribution.PlacedDocument{
		{ID: documentRoleManifest, Content: service.roleSource},
		{ID: documentRoleManifestSchema, Content: service.schemaSource},
	}
	if err := distribution.VerifyDocumentsRecorded(ctx, service.db, attribution, service.verification, local); err != nil {
		return refused(err)
	}

	placed := make([]distribution.PlacedDocument, 0, 2)
	for _, document := range []string{documentRoleManifest, documentRoleManifestSchema} {
		destination := destinationOf(service.manifest, placementOf(service.manifest, document))
		if destination == "" {
			return steprun.Result{
				Outcome:     effect.OutcomeFailed,
				RefusalKind: effect.RefusalWrongTargetState,
				Reason:      ReasonDocumentUnreadable,
				Missing:     []string{},
				Stop:        true,
			}
		}
		result, refusal := r.run(ctx, []string{sha256sumPath, destination}, nil)
		if refusal != nil {
			return *refusal
		}
		digest, readable := digestOf(result.Stdout)
		if result.ExitCode != 0 || !readable {
			return steprun.Result{
				Outcome:     effect.OutcomeFailed,
				RefusalKind: effect.RefusalCommandFailed,
				Reason:      ReasonDocumentUnreadable,
				Missing:     []string{},
				Stop:        true,
			}
		}
		placed = append(placed, distribution.PlacedDocument{ID: document, Digest: digest})
	}

	if err := distribution.VerifyDocumentsRecorded(ctx, service.db, attribution, service.verification, placed); err != nil {
		return refused(err)
	}
	return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent, Missing: []string{}}
}

func (r *session) packages(ctx context.Context) steprun.Result {
	service := r.service
	packages := declaredPackages(service.manifest, r.host.IntendedRoles)
	if len(packages) == 0 {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonPackagesUndeclared,
			Missing:     []string{},
			Stop:        true,
		}
	}

	installed, refusal := r.installed(ctx, packages)
	if refusal != nil {
		return *refusal
	}
	if len(installed) == len(packages) {
		return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent, Missing: []string{}}
	}

	command := entry.Entry{
		Command: entry.DnfPath,
		Arguments: append([]string{
			"-y", disablerepoAll, enablerepo + service.manifest.OfflineRepository, installVerb,
		}, packages...),
	}
	if refusal := r.apply(ctx, command.Argv()); refusal != nil {
		return *refusal
	}
	r.unchanged = false

	installed, refusal = r.installed(ctx, packages)
	if refusal != nil {
		return *refusal
	}
	if len(installed) != len(packages) {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalWrongTargetState,
			Reason:      ReasonPackageNotInstalled,
			Observed:    effect.StateAbsent,
			Missing:     []string{},
			Stop:        true,
		}
	}
	return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent, Missing: []string{}}
}

func (r *session) installed(ctx context.Context, packages []string) (map[string]bool, *steprun.Result) {
	found := map[string]bool{}
	for _, name := range packages {
		result, refusal := r.run(ctx, []string{rpmPath, queryArgument, name}, nil)
		if refusal != nil {
			return nil, refusal
		}
		if result.ExitCode == 0 {
			found[name] = true
		}
	}
	return found, nil
}

func (r *session) run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, *steprun.Result) {
	result, err := r.target.Run(ctx, argv, stdin)
	if err != nil {
		refusal := r.refusalOf(err)
		return adapter.Result{}, &refusal
	}
	return result, nil
}

func (r *session) apply(ctx context.Context, argv []string) *steprun.Result {
	result, refusal := r.run(ctx, argv, nil)
	if refusal != nil {
		return refusal
	}
	if result.ExitCode != 0 {
		failed := steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		return &failed
	}
	return nil
}

func (r *session) refusalOf(err error) steprun.Result {
	var refused *adapter.PolicyRefusal
	if errors.As(err, &refused) {
		return steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalPolicyRefused,
			Reason:      ReasonEntryNotEmitted,
			Missing:     []string{refused.Command},
			Command:     refused.Command,
			MissingList: refused.List,
			Stop:        true,
		}
	}
	return steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
}

func declaredPackages(manifest rolemanifest.Manifest, intended []inventory.IntendedRole) []string {
	unique := map[string]bool{}
	for _, role := range intended {
		if family, declared := familyOf(manifest, role.Role); declared {
			for _, name := range family.Packages {
				unique[name] = true
			}
			continue
		}
		for _, management := range manifest.ManagementRoles {
			if management.Role != role.Role {
				continue
			}
			for _, name := range management.Packages {
				unique[name] = true
			}
		}
	}

	packages := make([]string, 0, len(unique))
	for name := range unique {
		packages = append(packages, name)
	}
	sort.Strings(packages)
	return packages
}

func placementOf(manifest rolemanifest.Manifest, document string) string {
	agent := manifest.Bootstrap.Agent
	switch document {
	case documentRoleManifest:
		return agent.RoleManifest
	case documentRoleManifestSchema:
		return agent.RoleManifestSchema
	}
	return ""
}

func destinationOf(manifest rolemanifest.Manifest, name string) string {
	for _, placement := range manifest.Bootstrap.Placements {
		if placement.Name == name {
			return placement.Destination
		}
	}
	return ""
}

func refused(err error) steprun.Result {
	reason := ReasonCommandFailed
	var refusal *distribution.Refusal
	if errors.As(err, &refusal) {
		reason = refusal.Code
	}
	return steprun.Result{
		Outcome:     effect.OutcomeFailed,
		RefusalKind: effect.RefusalWrongTargetState,
		Reason:      reason,
		Missing:     []string{},
		Stop:        true,
	}
}
