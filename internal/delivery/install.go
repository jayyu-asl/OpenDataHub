package delivery

import (
	"context"
	"errors"
	"sort"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

const (
	catPath        = "/usr/bin/cat"
	disablerepoAll = "--disablerepo=*"
	enablerepo     = "--enablerepo="
	installVerb    = "install"
	listingArgv    = "--list"
	listingText    = entry.SudoPath + " " + entry.NonInteractive + " " + listingArgv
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
}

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

type session struct {
	service   *Service
	route     Route
	host      inventory.Host
	principal api.Principal
	cluster   string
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

	route, err := s.openRoute(ctx, host)
	if err != nil {
		return RunReport{}, err
	}
	defer func() { _ = route.Close() }()

	run := &session{
		service:   s,
		route:     route,
		host:      host,
		principal: api.Principal{Identity: input.Actor, Effective: input.Effective},
		cluster:   input.Cluster,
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
		if result.refusalKind != "" {
			result.operation = claimed.Instance
		}
		step := StepReport{
			Step:              claimed.Instance,
			TargetRef:         claimed.TargetRef,
			Outcome:           result.outcome,
			RefusalKind:       result.refusalKind,
			Reason:            result.reason,
			Probe:             claimed.Probe,
			ObservedState:     result.observed,
			MissingPrivileges: result.missing,
		}
		if step.MissingPrivileges == nil {
			step.MissingPrivileges = []string{}
		}
		report.Steps = append(report.Steps, step)
		report.MissingPrivileges = append(report.MissingPrivileges, result.missing...)

		decision, err := s.attempts.Result(ctx, attempt.ResultInput{
			AgentID:           attempt.HolderManager,
			AttemptID:         claimed.AttemptID,
			Fence:             claimed.Fence,
			Outcome:           result.outcome,
			RefusalKind:       result.refusalKind,
			Probe:             claimed.Probe,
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
			return RunReport{}, err
		}
		if !decision.Accepted || result.stop {
			report.Refused = result.reason
			break
		}
	}

	after, err := s.operations.Get(ctx, input.Cluster, recorded.ID)
	if err != nil {
		return RunReport{}, err
	}
	report.State = after.State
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

func (r *session) execute(ctx context.Context, step string) outcome {
	switch step {
	case StepDocuments:
		return r.documents(ctx)
	case StepPackages:
		return r.packages(ctx)
	case StepPayload:
		return r.payload(ctx)
	}
	return outcome{
		outcome:     effect.OutcomeFailed,
		refusalKind: effect.RefusalWrongTargetState,
		reason:      ReasonEntryNotEmitted,
		missing:     []string{},
		stop:        true,
	}
}

func (r *session) documents(ctx context.Context) outcome {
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
			return outcome{
				outcome:     effect.OutcomeFailed,
				refusalKind: effect.RefusalWrongTargetState,
				reason:      ReasonDocumentUnreadable,
				missing:     []string{},
				stop:        true,
			}
		}
		result, err := r.route.Run(ctx, []string{catPath, destination}, nil)
		if err != nil || result.ExitCode != 0 {
			return outcome{
				outcome:     effect.OutcomeFailed,
				refusalKind: effect.RefusalCommandFailed,
				reason:      ReasonDocumentUnreadable,
				missing:     []string{},
				stop:        true,
			}
		}
		placed = append(placed, distribution.PlacedDocument{ID: document, Content: []byte(result.Stdout)})
	}

	if err := distribution.VerifyDocumentsRecorded(ctx, service.db, attribution, service.verification, placed); err != nil {
		return refused(err)
	}
	return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent, missing: []string{}}
}

func (r *session) packages(ctx context.Context) outcome {
	service := r.service
	packages := declaredPackages(service.manifest, r.host.IntendedRoles)
	if len(packages) == 0 {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonPackagesUndeclared,
			missing:     []string{},
			stop:        true,
		}
	}

	installed, err := r.installed(ctx, packages)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if len(installed) == len(packages) {
		return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent, missing: []string{}}
	}

	command := entry.Entry{
		Command: entry.DnfPath,
		Arguments: append([]string{
			"-y", disablerepoAll, enablerepo + service.manifest.OfflineRepository, installVerb,
		}, packages...),
	}
	text := command.Text()
	if !service.list.Admits(text) {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      ReasonEntryNotEmitted,
			missing:     []string{text},
			command:     text,
			missingList: service.list.Account,
			stop:        true,
		}
	}

	if refusal := r.listing(ctx, []string{text}); refusal != nil {
		return *refusal
	}

	result, err := r.route.Run(ctx, command.SudoArgv(), nil)
	if err != nil {
		return failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	}
	if result.ExitCode != 0 {
		refusal := failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		probe, probeErr := r.route.Run(ctx, command.PermitProbeArgv(), nil)
		if sshroute.PermitOf(probe, probeErr) == sshroute.PermitDenied {
			refusal.refusalKind = effect.RefusalPolicyRefused
			refusal.reason = ReasonPrivilegesMissing
			refusal.missing = []string{text}
			refusal.command = text
			refusal.missingList = service.list.Account
		}
		return refusal
	}

	installed, err = r.installed(ctx, packages)
	if err != nil || len(installed) != len(packages) {
		return outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalWrongTargetState,
			reason:      ReasonPackageNotInstalled,
			observed:    effect.StateAbsent,
			missing:     []string{},
			stop:        true,
		}
	}
	return outcome{outcome: effect.OutcomeObserved, observed: effect.StatePresent, missing: []string{}}
}

func (r *session) listing(ctx context.Context, required []string) *outcome {
	refused := func(reason string, missing []string) *outcome {
		return &outcome{
			outcome:     effect.OutcomeFailed,
			refusalKind: effect.RefusalPolicyRefused,
			reason:      reason,
			missing:     missing,
			command:     listingText,
			missingList: r.service.list.Account,
			stop:        true,
		}
	}
	result, err := r.route.Run(ctx, []string{entry.SudoPath, entry.NonInteractive, listingArgv}, nil)
	if err != nil || result.ExitCode != 0 {
		return refused(ReasonListingRefused, []string{})
	}

	effective, err := sudoers.ParseListing(result.Stdout)
	if err != nil {
		return refused(ReasonListingRefused, []string{})
	}

	comparison := privilege.Compare(r.service.list.Account, required, effective)
	if !comparison.Covers() {
		return refused(ReasonPrivilegesMissing, comparison.Lines())
	}
	return nil
}

func (r *session) installed(ctx context.Context, packages []string) (map[string]bool, error) {
	found := map[string]bool{}
	for _, name := range packages {
		result, err := r.route.Run(ctx, []string{rpmPath, queryArgument, name}, nil)
		if err != nil {
			return nil, err
		}
		if result.ExitCode == 0 {
			found[name] = true
		}
	}
	return found, nil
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

func refused(err error) outcome {
	reason := ReasonCommandFailed
	var refusal *distribution.Refusal
	if errors.As(err, &refusal) {
		reason = refusal.Code
	}
	return outcome{
		outcome:     effect.OutcomeFailed,
		refusalKind: effect.RefusalWrongTargetState,
		reason:      reason,
		missing:     []string{},
		stop:        true,
	}
}

func failed(reason, refusalKind string) outcome {
	return outcome{
		outcome:     effect.OutcomeFailed,
		refusalKind: refusalKind,
		reason:      reason,
		missing:     []string{},
		stop:        true,
	}
}
