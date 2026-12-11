package component

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	Kind = operation.KindComponentOperation

	ReasonHostNotFound          = "host_not_found"
	ReasonPlacementUndeclared   = "placement_undeclared"
	ReasonRoleUndeclared        = "role_undeclared"
	ReasonInstanceUndeclared    = "instance_undeclared"
	ReasonOperationUnknown      = "operation_unknown"
	ReasonActionUndeclared      = "action_undeclared"
	ReasonActionWithoutActuator = "action_without_actuator"
	ReasonOperationNotFound     = "operation_not_found"
	ReasonOperationKind         = "operation_kind"
	ReasonOperationTarget       = "operation_target"
	ReasonTargetUnbound         = "target_unbound"
	ReasonDefinitionUnusable    = "definition_unusable"
	ReasonAdapterUnusable       = "adapter_unusable"
	ReasonInstanceState         = "instance_state_absent"
	ReasonActionPortNotLiteral  = "action_port_not_literal"
	objectComponentOperation    = "component_operation"
	refSeparator                = "/"
	maxRunSteps                 = 64
)

var ErrNotWired = errors.New("component: the inventory, attempt, operation or adapter service is not wired")

type TargetBinder func(ctx context.Context, host inventory.Host, operation string) (adapter.Target, error)

type RenderedValues interface {
	RenderedValues(ctx context.Context, cluster, definitionID, role string) (map[string]map[string]string, error)
}

type Options struct {
	Inventory   *inventory.Service
	Attempts    *attempt.Manager
	Operations  *operation.Service
	Definitions definition.Registry
	Adapters    *adapter.Registry
	Target      TargetBinder
	Rendered    RenderedValues
	DB          *store.DB
}

type Service struct {
	inventory   *inventory.Service
	attempts    *attempt.Manager
	operations  *operation.Service
	definitions definition.Registry
	adapters    *adapter.Registry
	target      TargetBinder
	rendered    RenderedValues
	db          *store.DB
}

type Locator struct {
	Cluster  string
	HostID   string
	Service  string
	Role     string
	Instance string
}

type SubmitInput struct {
	Locator
	IdempotencyKey string
	Operation      adapter.Operation
	Action         string
	Actor          string
	Effective      string
	CorrelationID  string
}

type RunInput struct {
	Locator
	OperationID   string
	CorrelationID string
}

type GetInput struct {
	Locator
	OperationID string
}

type Prerequisite struct {
	Code        string `json:"code"`
	Description string `json:"description"`
}

type Record struct {
	Operation             operation.Operation `json:"operation"`
	Service               string              `json:"service"`
	Host                  string              `json:"host"`
	Role                  string              `json:"role"`
	Instance              string              `json:"instance"`
	RecoveryPrerequisites []Prerequisite      `json:"recovery_prerequisites"`
	Action                *ActionRecord       `json:"action,omitempty"`
}

type StepReport struct {
	Step           string `json:"step"`
	TargetRef      string `json:"target_ref"`
	Outcome        string `json:"outcome"`
	RefusalKind    string `json:"refusal_kind"`
	Refusal        string `json:"refusal"`
	Probe          string `json:"probe"`
	ObservedState  string `json:"observed_state"`
	Satisfies      bool   `json:"satisfies"`
	EvidenceDigest string `json:"evidence_digest"`
	Decision       string `json:"decision"`
	ActuatorUnit   string `json:"actuator_unit"`
	ActuatorState  string `json:"actuator_state"`
	CommandDigest  string `json:"command_digest"`
	Command        string `json:"command"`
	MissingList    string `json:"missing_list"`
	ExitStatus     int32  `json:"exit_status"`
	Stdout         string `json:"stdout"`
	Stderr         string `json:"stderr"`
}

type ActionRecord struct {
	Action        string `json:"action"`
	Unit          string `json:"unit"`
	CommandDigest string `json:"command_digest"`
}

type Command struct {
	Action        string `json:"action"`
	Unit          string `json:"unit"`
	ExecStart     string `json:"exec_start"`
	CommandDigest string `json:"command_digest"`
}

type RunReport struct {
	OperationID string       `json:"operation_id"`
	State       string       `json:"state"`
	Service     string       `json:"service"`
	Host        string       `json:"host"`
	Role        string       `json:"role"`
	Instance    string       `json:"instance"`
	Steps       []StepReport `json:"steps"`
	Refused     string       `json:"refused"`
}

type deployment struct {
	locator     Locator
	declaration definition.Definition
	selected    adapter.Adapter
	host        inventory.Host
	role        definition.Role
}

func New(opts Options) (*Service, error) {
	if opts.Inventory == nil || opts.Attempts == nil || opts.Operations == nil || opts.Adapters == nil {
		return nil, ErrNotWired
	}
	return &Service{
		inventory:   opts.Inventory,
		attempts:    opts.Attempts,
		operations:  opts.Operations,
		definitions: opts.Definitions,
		adapters:    opts.Adapters,
		target:      opts.Target,
		rendered:    opts.Rendered,
		db:          opts.DB,
	}, nil
}

func (s *Service) Submit(ctx context.Context, input SubmitInput) (Record, error) {
	if input.Action == "" && !operationKnown(input.Operation) {
		return Record{}, api.Deny(api.CodeInvalidRequest, map[string]string{
			"field":  "operation",
			"reason": ReasonOperationUnknown,
		})
	}

	found, err := s.deploy(ctx, input.Locator)
	if err != nil {
		return Record{}, err
	}
	if input.Action != "" {
		if err := s.refuseActionPort(ctx, input.Locator, found.selected); err != nil {
			return Record{}, err
		}
	}
	var plan operation.Plan
	if input.Action != "" {
		plan, err = ActionPlan(found.declaration, found.host.DNSName, input.Role, input.Instance, input.Action)
	} else {
		plan, err = Plan(found.declaration, found.selected, found.host.DNSName, input.Role, input.Instance, input.Operation)
	}
	if err != nil {
		return Record{}, err
	}

	submitted, err := s.operations.Submit(ctx, operation.Submission{
		Scope:          input.Cluster,
		IdempotencyKey: input.IdempotencyKey,
		Kind:           Kind,
		Plan:           plan,
		Actor:          input.Actor,
		Effective:      input.Effective,
		CorrelationID:  input.CorrelationID,
	})
	if err != nil {
		return Record{}, err
	}
	return s.record(found, submitted.Operation), nil
}

func (s *Service) refuseActionPort(ctx context.Context, locator Locator, selected adapter.Adapter) error {
	if s.rendered == nil {
		return nil
	}
	values, err := s.rendered.RenderedValues(ctx, locator.Cluster, locator.Service, locator.Role)
	if err != nil {
		return err
	}
	return RefuseActionPort(locator, selected, values)
}

func RefuseActionPort(locator Locator, selected adapter.Adapter, values map[string]map[string]string) error {
	guard, guarded := selected.(adapter.ActionPortGuard)
	if !guarded {
		return nil
	}
	key, port := guard.ActionPort()
	rendered := values[locator.Instance][key]
	if rendered == "" || rendered == port {
		return nil
	}
	return api.Deny(api.CodePreconditionFailed, map[string]string{
		"reason":   ReasonActionPortNotLiteral,
		"role":     locator.Role,
		"instance": locator.Instance,
		"key":      key,
		"port":     port,
		"rendered": rendered,
	})
}

func (s *Service) Run(ctx context.Context, input RunInput) (RunReport, error) {
	found, err := s.deploy(ctx, input.Locator)
	if err != nil {
		return RunReport{}, err
	}
	recorded, err := s.recorded(ctx, input.Locator, input.OperationID)
	if err != nil {
		return RunReport{}, err
	}

	var declared operation.Plan
	if action := actionOfPlan(recorded.Plan); action != "" {
		declared, err = ActionPlan(found.declaration, found.host.DNSName, input.Role, input.Instance, action)
	} else {
		declared, err = Plan(found.declaration, found.selected, found.host.DNSName, input.Role, input.Instance, operationOf(recorded.Plan))
	}
	if err != nil {
		return RunReport{}, err
	}
	if !samePlan(recorded.Plan, declared) {
		return RunReport{}, api.Deny(api.CodeConflict, map[string]string{
			"reason":   ReasonOperationTarget,
			"service":  input.Service,
			"role":     input.Role,
			"instance": input.Instance,
		})
	}

	if s.target == nil {
		return RunReport{}, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonTargetUnbound})
	}
	target, err := s.target(ctx, found.host, operationLabel(recorded.ID, string(operationOf(recorded.Plan))))
	if err != nil {
		return RunReport{}, err
	}
	defer closeTarget(target)

	report := RunReport{
		OperationID: recorded.ID,
		Service:     found.declaration.ID,
		Host:        found.host.DNSName,
		Role:        found.role.Role,
		Instance:    input.Instance,
		Steps:       []StepReport{},
	}

	for range maxRunSteps {
		claimed, err := s.attempts.ClaimManaged(ctx, attempt.ManagedClaimInput{
			Holder:      attempt.HolderManager,
			Host:        found.host.DNSName,
			OperationID: recorded.ID,
		})
		if err != nil {
			return RunReport{}, err
		}
		if !claimed.HasWork {
			break
		}

		step, refused, err := s.advance(ctx, found, target, claimed, recorded.ID, input.CorrelationID)
		if err != nil {
			return RunReport{}, err
		}
		report.Steps = append(report.Steps, step)
		if refused != "" {
			report.Refused = refused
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

func (s *Service) Get(ctx context.Context, input GetInput) (Record, error) {
	found, err := s.deploy(ctx, input.Locator)
	if err != nil {
		return Record{}, err
	}
	recorded, err := s.recorded(ctx, input.Locator, input.OperationID)
	if err != nil {
		return Record{}, err
	}
	return s.record(found, recorded), nil
}

func (s *Service) Bound() bool {
	return s.target != nil
}

func (s *Service) Observe(ctx context.Context, locator Locator) (adapter.Observation, error) {
	found, err := s.deploy(ctx, locator)
	if err != nil {
		return adapter.Observation{}, err
	}
	if s.target == nil {
		return adapter.Observation{}, api.Deny(api.CodeUnavailable, map[string]string{"reason": ReasonTargetUnbound})
	}
	target, err := s.target(ctx, found.host, operationLabel("", string(adapter.OperationObserve)))
	if err != nil {
		return adapter.Observation{}, err
	}
	defer closeTarget(target)
	return operate(ctx, found.selected, adapter.Request{
		Definition: found.declaration.Identity(),
		Service:    found.declaration.ID,
		Role:       locator.Role,
		Instance:   locator.Instance,
		Operation:  adapter.OperationObserve,
	}, target)
}

func closeTarget(target adapter.Target) {
	if closer, ok := target.(io.Closer); ok {
		_ = closer.Close()
	}
}

func (s *Service) advance(ctx context.Context, found deployment, target adapter.Target, claimed attempt.ManagedClaimed, operationID, correlationID string) (StepReport, string, error) {
	wanted := adapter.Operation(claimed.Step)
	request := adapter.Request{
		Definition: found.declaration.Identity(),
		Service:    found.declaration.ID,
		Role:       found.role.Role,
		Instance:   claimed.Instance,
		Operation:  wanted,
	}

	report := StepReport{Step: claimed.Step, TargetRef: claimed.TargetRef, Probe: claimed.Probe}
	var reading adapter.Observation
	var refusal *refusal
	if claimed.Probe == effect.ProbeActuatorResult {
		report.ActuatorUnit = effect.ActuatorActionUnitName(found.declaration.ID, claimed.Step, claimed.Instance)
		reading, refusal = actuate(ctx, found.selected, adapter.ActionRequest{Request: request, Action: claimed.Step}, target)
		report.ActuatorState = reading.ActuatorState
		report.CommandDigest = reading.CommandDigest
	} else {
		reading, refusal = invoke(ctx, found.selected, request, target)
	}

	input := attempt.ResultInput{
		AgentID:       attempt.HolderManager,
		AttemptID:     claimed.AttemptID,
		Fence:         claimed.Fence,
		CorrelationID: correlationID,
		Source:        attempt.SourceManager,
	}
	refused := ""
	if refusal == nil {
		input.Outcome = effect.OutcomeObserved
		input.Observation = &reading
		report.Outcome = effect.OutcomeObserved
		report.ObservedState = reading.ObservedState
		report.Satisfies = reading.Satisfies
		report.EvidenceDigest = reading.EvidenceDigest
		report.ExitStatus = reading.ExitStatus
		report.Stdout = string(reading.Stdout)
		report.Stderr = string(reading.Stderr)
	} else {
		report.Outcome = effect.OutcomeFailed
		report.RefusalKind = refusal.kind
		report.Refusal = refusal.code
		report.Command = refusal.command
		report.MissingList = refusal.missingList
		refused = refusal.code
		input.Outcome = effect.OutcomeFailed
		input.RefusalKind = report.RefusalKind
		input.Operation = claimed.Step
		input.Command = refusal.command
		input.MissingList = refusal.missingList
		input.Reason = refusal.detail
	}

	decision, err := s.attempts.Result(ctx, input)
	if err != nil {
		return StepReport{}, "", err
	}
	report.Decision = decision.Reason
	if !decision.Accepted {
		refused = decision.Reason
	} else if refusal == nil {
		if err := s.recordState(ctx, found, wanted, claimed.Instance, reading.ObservedState, reading.EvidenceDigest, operationID); err != nil {
			return StepReport{}, "", err
		}
	}
	return report, refused, nil
}

type refusal struct {
	code        string
	kind        string
	detail      string
	command     string
	missingList string
}

func refusalOf(err error) *refusal {
	var policy *adapter.PolicyRefusal
	if errors.As(err, &policy) {
		refused := steprun.PolicyRefused(policy)
		return &refusal{
			code:        refused.RefusalKind,
			kind:        refused.RefusalKind,
			detail:      policy.Error(),
			command:     refused.Command,
			missingList: refused.MissingList,
		}
	}
	var typed *adapter.Refusal
	if errors.As(err, &typed) {
		return &refusal{code: typed.Code, kind: effect.RefusalWrongTargetState, detail: typed.Detail}
	}
	return &refusal{code: ReasonAdapterUnusable, kind: effect.RefusalCommandFailed, detail: err.Error()}
}

func invoke(ctx context.Context, selected adapter.Adapter, request adapter.Request, target adapter.Target) (adapter.Observation, *refusal) {
	reading, err := operate(ctx, selected, request, target)
	if err == nil {
		return reading, nil
	}
	return reading, refusalOf(err)
}

func operate(ctx context.Context, selected adapter.Adapter, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	switch request.Operation {
	case adapter.OperationInstall:
		return selected.Install(ctx, request, target)
	case adapter.OperationConfigure:
		return selected.Configure(ctx, request, target)
	case adapter.OperationObserve:
		return selected.Observe(ctx, request, target)
	case adapter.OperationDrain:
		return selected.Drain(ctx, request, target)
	case adapter.OperationChange:
		return selected.Change(ctx, request, target)
	case adapter.OperationAdopt:
		return selected.Adopt(ctx, request, target)
	case adapter.OperationOffboard:
		return selected.Offboard(ctx, request, target)
	}
	return adapter.Observation{}, fmt.Errorf("component: no adapter method for %q", request.Operation)
}

func Plan(declaration definition.Definition, selected adapter.Adapter, host, role, instance string, wanted adapter.Operation) (operation.Plan, error) {
	declared, found := declaration.Role(role)
	if !found {
		return operation.Plan{}, api.Deny(api.CodeInvalidRequest, map[string]string{
			"reason":  ReasonRoleUndeclared,
			"service": declaration.ID,
			"role":    role,
		})
	}
	if !declaresInstance(declared, instance) {
		return operation.Plan{}, api.Deny(api.CodeInvalidRequest, map[string]string{
			"reason":   ReasonInstanceUndeclared,
			"service":  declaration.ID,
			"role":     role,
			"instance": instance,
		})
	}

	action, found := actionOf(selected, wanted)
	if !found {
		return operation.Plan{}, api.Deny(api.CodePreconditionFailed, map[string]string{
			"reason":    ReasonActionUndeclared,
			"service":   declaration.ID,
			"operation": string(wanted),
		})
	}

	plan := operation.Plan{Steps: []operation.Step{{
		Name: string(wanted),
		Targets: []operation.Target{{
			Ref:          TargetRef(declaration.ID, host, instance),
			DesiredState: action.DesiredState,
			Probe:        action.Probe,
			EffectClass:  action.EffectClass,
		}},
	}}}
	if err := plan.Validate(); err != nil {
		return operation.Plan{}, err
	}
	return plan, nil
}

func TargetRef(service, host, instance string) string {
	return service + refSeparator + host + refSeparator + instance
}

func operationLabel(operationID, step string) string {
	if operationID == "" {
		return step
	}
	return operationID + refSeparator + step
}

func declaresInstance(role definition.Role, instance string) bool {
	if strings.TrimSpace(instance) == "" {
		return false
	}
	if role.Instances.Kind == definition.InstancesVariable {
		return effect.Literal(instance)
	}
	for _, declared := range role.Instances.Values {
		if declared == instance {
			return true
		}
	}
	return false
}

func actionOf(selected adapter.Adapter, wanted adapter.Operation) (adapter.Action, bool) {
	for _, declared := range selected.Actions() {
		if declared.Operation == wanted {
			return declared, true
		}
	}
	return adapter.Action{}, false
}

func operationKnown(wanted adapter.Operation) bool {
	if strings.TrimSpace(string(wanted)) == "" {
		return false
	}
	for _, declared := range adapter.Operations() {
		if declared == wanted {
			return true
		}
	}
	return false
}

func operationOf(plan operation.Plan) adapter.Operation {
	if len(plan.Steps) == 0 {
		return ""
	}
	return adapter.Operation(plan.Steps[0].Name)
}

func samePlan(recorded, declared operation.Plan) bool {
	if len(recorded.Steps) != 1 || len(declared.Steps) != 1 {
		return false
	}
	if recorded.Steps[0].Name != declared.Steps[0].Name || len(recorded.Steps[0].Targets) != 1 {
		return false
	}
	return sameTarget(recorded.Steps[0].Targets[0], declared.Steps[0].Targets[0])
}

func sameTarget(recorded, declared operation.Target) bool {
	return recorded.Ref == declared.Ref && recorded.DesiredState == declared.DesiredState &&
		recorded.Probe == declared.Probe && recorded.EffectClass == declared.EffectClass &&
		strings.Join(recorded.Command, " ") == strings.Join(declared.Command, " ") && recorded.Stdin == declared.Stdin
}

func (s *Service) deploy(ctx context.Context, locator Locator) (deployment, error) {
	host, err := s.host(ctx, locator.Cluster, locator.HostID)
	if err != nil {
		return deployment{}, err
	}
	if !placed(host, locator.Role, locator.Instance) {
		return deployment{}, api.Deny(api.CodePreconditionFailed, map[string]string{
			"reason":   ReasonPlacementUndeclared,
			"host":     host.DNSName,
			"role":     locator.Role,
			"instance": locator.Instance,
		})
	}

	identity := definition.Identity{ID: locator.Service, Major: definition.SupportedMajor}
	declaration, err := s.definitions.Select(identity)
	if err != nil {
		return deployment{}, unusable(err, ReasonDefinitionUnusable, api.CodeNotFound, identity)
	}
	selected, err := s.adapters.Select(identity)
	if err != nil {
		return deployment{}, unusable(err, ReasonAdapterUnusable, api.CodePreconditionFailed, identity)
	}
	role, _ := declaration.Role(locator.Role)

	return deployment{locator: locator, declaration: declaration, selected: selected, host: host, role: role}, nil
}

func (s *Service) host(ctx context.Context, cluster, hostID string) (inventory.Host, error) {
	hosts, err := s.inventory.ListHosts(ctx, cluster)
	if err != nil {
		return inventory.Host{}, err
	}
	for _, host := range hosts {
		if host.HostID == hostID {
			return host, nil
		}
	}
	return inventory.Host{}, api.Deny(api.CodeNotFound, map[string]string{"reason": ReasonHostNotFound, "host": hostID})
}

func (s *Service) recorded(ctx context.Context, locator Locator, operationID string) (operation.Operation, error) {
	recorded, err := s.operations.Get(ctx, locator.Cluster, operationID)
	if err != nil {
		return operation.Operation{}, api.Deny(api.CodeNotFound, map[string]string{"reason": ReasonOperationNotFound})
	}
	if recorded.Kind != Kind {
		return operation.Operation{}, api.Deny(api.CodeConflict, map[string]string{
			"reason": ReasonOperationKind,
			"kind":   string(recorded.Kind),
		})
	}
	return recorded, nil
}

func (s *Service) record(found deployment, recorded operation.Operation) Record {
	request := adapter.Request{
		Definition: found.declaration.Identity(),
		Service:    found.declaration.ID,
		Role:       found.locator.Role,
		Instance:   found.locator.Instance,
		Operation:  operationOf(recorded.Plan),
	}
	declared := found.selected.RecoveryPrerequisites(request)
	prerequisites := make([]Prerequisite, 0, len(declared))
	for _, prerequisite := range declared {
		prerequisites = append(prerequisites, Prerequisite{Code: prerequisite.Code, Description: prerequisite.Description})
	}

	return Record{
		Action:                actionRecordOf(found.declaration, found.locator.Role, found.locator.Instance, recorded.Plan),
		Operation:             recorded,
		Service:               found.declaration.ID,
		Host:                  found.host.DNSName,
		Role:                  found.locator.Role,
		Instance:              found.locator.Instance,
		RecoveryPrerequisites: prerequisites,
	}
}

func placed(host inventory.Host, role, instance string) bool {
	for _, intended := range host.IntendedRoles {
		if intended.Role == role && intended.Instance == instance {
			return true
		}
	}
	return false
}

func unusable(err error, reason, code string, identity definition.Identity) error {
	params := map[string]string{
		"reason":     reason,
		"definition": identity.ID,
		"major":      fmt.Sprint(identity.Major),
	}
	var refused *definition.Refusal
	if errors.As(err, &refused) {
		params["cause"] = refused.Code
	}
	var selection *adapter.Refusal
	if errors.As(err, &selection) {
		params["cause"] = selection.Code
	}
	return api.Deny(code, params)
}

func ActionPlan(declaration definition.Definition, host, role, instance, actionID string) (operation.Plan, error) {
	declared, found := declaration.Role(role)
	if !found {
		return operation.Plan{}, api.Deny(api.CodeInvalidRequest, map[string]string{
			"reason":  ReasonRoleUndeclared,
			"service": declaration.ID,
			"role":    role,
		})
	}
	if !declaresInstance(declared, instance) {
		return operation.Plan{}, api.Deny(api.CodeInvalidRequest, map[string]string{
			"reason":   ReasonInstanceUndeclared,
			"service":  declaration.ID,
			"role":     role,
			"instance": instance,
		})
	}
	action, found := declaredAction(declared, actionID)
	if !found {
		return operation.Plan{}, api.Deny(api.CodePreconditionFailed, map[string]string{
			"reason":  ReasonActionUndeclared,
			"service": declaration.ID,
			"action":  actionID,
		})
	}
	plan := operation.Plan{Steps: []operation.Step{{
		Name: action.ID,
		Targets: []operation.Target{{
			Ref:          TargetRef(action.ID, host, instance),
			DesiredState: effect.StateActive,
			Probe:        effect.ProbeActuatorResult,
			EffectClass:  action.EffectClass,
		}},
	}}}
	if err := plan.Validate(); err != nil {
		return operation.Plan{}, err
	}
	return plan, nil
}

func declaredAction(role definition.Role, actionID string) (definition.Action, bool) {
	for _, declared := range role.Actions {
		if declared.ID == actionID {
			return declared, true
		}
	}
	return definition.Action{}, false
}

func actionOfPlan(plan operation.Plan) string {
	if len(plan.Steps) != 1 || len(plan.Steps[0].Targets) != 1 {
		return ""
	}
	if plan.Steps[0].Targets[0].Probe != effect.ProbeActuatorResult {
		return ""
	}
	return plan.Steps[0].Name
}

func actuate(ctx context.Context, selected adapter.Adapter, request adapter.ActionRequest, target adapter.Target) (adapter.Observation, *refusal) {
	actioner, ok := selected.(adapter.Actioner)
	if !ok {
		return adapter.Observation{}, &refusal{code: ReasonActionWithoutActuator, kind: effect.RefusalWrongTargetState, detail: request.Action}
	}
	reading, err := actioner.Action(ctx, request, target)
	if err == nil {
		return reading, nil
	}
	return reading, refusalOf(err)
}

func actionRecordOf(declaration definition.Definition, role, instance string, plan operation.Plan) *ActionRecord {
	actionID := actionOfPlan(plan)
	if actionID == "" {
		return nil
	}
	declared, found := declaration.Role(role)
	if !found {
		return nil
	}
	action, found := declaredAction(declared, actionID)
	if !found {
		return nil
	}
	return &ActionRecord{
		Action:        action.ID,
		Unit:          effect.ActuatorActionUnitName(declaration.ID, action.ID, instance),
		CommandDigest: commandDigest(literalExecStart(action, instance)),
	}
}

func commandDigest(line []string) string {
	sum := sha256.Sum256([]byte(strings.Join(line, " ")))
	return hex.EncodeToString(sum[:])
}

func literalExecStart(action definition.Action, instance string) []string {
	line := []string{definition.PayloadPlaceholder + "/" + action.Actuator.Executable}
	for _, argument := range action.Actuator.Arguments {
		line = append(line, strings.ReplaceAll(argument, definition.InstancePlaceholder, instance))
	}
	return line
}

func (s *Service) Command(ctx context.Context, input GetInput) (Command, error) {
	located, err := s.deploy(ctx, input.Locator)
	if err != nil {
		return Command{}, err
	}
	recorded, err := s.recorded(ctx, input.Locator, input.OperationID)
	if err != nil {
		return Command{}, err
	}
	actionID := actionOfPlan(recorded.Plan)
	declared, found := located.declaration.Role(located.locator.Role)
	if actionID == "" || !found {
		return Command{}, api.Deny(api.CodePreconditionFailed, map[string]string{
			"reason":    ReasonActionUndeclared,
			"operation": recorded.ID,
		})
	}
	action, found := declaredAction(declared, actionID)
	if !found {
		return Command{}, api.Deny(api.CodePreconditionFailed, map[string]string{
			"reason": ReasonActionUndeclared,
			"action": actionID,
		})
	}
	line := literalExecStart(action, input.Instance)
	return Command{
		Action:        action.ID,
		Unit:          effect.ActuatorActionUnitName(located.declaration.ID, action.ID, input.Instance),
		ExecStart:     strings.Join(line, " "),
		CommandDigest: commandDigest(line),
	}, nil
}
