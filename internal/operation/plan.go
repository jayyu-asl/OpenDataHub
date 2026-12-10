package operation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

type Kind string

const (
	KindComponentOperation Kind = attempt.KindComponentOperation
	KindAgentCommand       Kind = attempt.KindAgentCommand
)

const (
	ProbeUnitActive          = effect.ProbeUnitActive
	ProbeUnitInactive        = effect.ProbeUnitInactive
	ProbeActuatorResult      = effect.ProbeActuatorResult
	ProbePatroniLeader       = effect.ProbePatroniLeader
	ProbePatroniReplica      = effect.ProbePatroniReplica
	ProbeEffectivePrivileges = effect.ProbeEffectivePrivileges
	ProbeAccountPresent      = effect.ProbeAccountPresent
	ProbePathPresent         = effect.ProbePathPresent
	ProbeAgentEnrolled       = effect.ProbeAgentEnrolled
	ProbePackageInstalled    = effect.ProbePackageInstalled
	ProbeComponentInstalled  = effect.ProbeComponentInstalled
	ProbeComponentConfigured = effect.ProbeComponentConfigured
	ProbeComponentServing    = effect.ProbeComponentServing
	ProbeComponentDrained    = effect.ProbeComponentDrained
	ProbeCommandCompleted    = effect.ProbeCommandCompleted

	PreflightService      = "privilege-preflight"
	PreflightInstance     = "listing"
	PreflightDesiredState = "listed"

	EffectSafelyRetransmittable = effect.EffectSafelyRetransmittable
	EffectObserveFirst          = effect.EffectObserveFirst
	EffectNonRetryable          = effect.EffectNonRetryable

	ReasonRequired   = "required"
	ReasonTooLong    = "too_long"
	ReasonUnknown    = "unknown"
	ReasonDuplicate  = "duplicate"
	ReasonUnresolved = "unresolved"
	ReasonCycle      = "cycle"
	ReasonMalformed  = "malformed"

	ReasonUnitNotDeclared = "unit_not_declared"

	maxPlanSteps          = 64
	maxStepTargets        = 256
	maxStepDependencies   = 64
	maxStepNameLength     = 255
	maxTargetRefLength    = 255
	maxCommandArguments   = 64
	maxCommandArgument    = 1024
	maxCommandStdin       = 1 << 16
	maxDesiredStateLength = 255
	maxKindLength         = 64
	maxKeyLength          = 255
	refSeparator          = "/"
	refParts              = 3
)

type FieldError struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

func (e *FieldError) Error() string {
	return "operation: " + e.Field + " is " + e.Reason
}

type Plan struct {
	Steps []Step `json:"steps"`
}

type Step struct {
	Name      string   `json:"name"`
	DependsOn []string `json:"depends_on,omitempty"`
	Targets   []Target `json:"targets"`
}

type Target struct {
	Ref          string   `json:"ref"`
	DesiredState string   `json:"desired_state"`
	Probe        string   `json:"probe"`
	EffectClass  string   `json:"effect_class"`
	Command      []string `json:"command,omitempty"`
	Stdin        string   `json:"stdin,omitempty"`
}

var effectClasses = map[string]struct{}{
	EffectSafelyRetransmittable: {},
	EffectObserveFirst:          {},
	EffectNonRetryable:          {},
}

func (p Plan) Validate() error {
	if len(p.Steps) == 0 {
		return &FieldError{Field: "plan.steps", Reason: ReasonRequired}
	}
	if len(p.Steps) > maxPlanSteps {
		return &FieldError{Field: "plan.steps", Reason: ReasonTooLong}
	}

	known := make(map[string]int, len(p.Steps))
	for index, step := range p.Steps {
		field := fmt.Sprintf("plan.steps[%d].name", index)
		if strings.TrimSpace(step.Name) == "" {
			return &FieldError{Field: field, Reason: ReasonRequired}
		}
		if len(step.Name) > maxStepNameLength {
			return &FieldError{Field: field, Reason: ReasonTooLong}
		}
		if _, found := known[step.Name]; found {
			return &FieldError{Field: field, Reason: ReasonDuplicate}
		}
		known[step.Name] = index
	}

	for index, step := range p.Steps {
		if err := validateStepTargets(index, step); err != nil {
			return err
		}
	}

	return detectCycles(p.Steps, known)
}

func validateStepTargets(index int, step Step) error {
	field := fmt.Sprintf("plan.steps[%d]", index)
	if len(step.DependsOn) > maxStepDependencies {
		return &FieldError{Field: field + ".depends_on", Reason: ReasonTooLong}
	}
	if len(step.Targets) == 0 {
		return &FieldError{Field: field + ".targets", Reason: ReasonRequired}
	}
	if len(step.Targets) > maxStepTargets {
		return &FieldError{Field: field + ".targets", Reason: ReasonTooLong}
	}

	references := make(map[string]struct{}, len(step.Targets))
	for targetIndex, target := range step.Targets {
		targetField := fmt.Sprintf("%s.targets[%d]", field, targetIndex)
		if err := validateTarget(targetField, target); err != nil {
			return err
		}
		if _, found := references[target.Ref]; found {
			return &FieldError{Field: targetField + ".ref", Reason: ReasonDuplicate}
		}
		references[target.Ref] = struct{}{}
	}
	return nil
}

func validateTarget(field string, target Target) error {
	if strings.TrimSpace(target.Ref) == "" {
		return &FieldError{Field: field + ".ref", Reason: ReasonRequired}
	}
	if len(target.Ref) > maxTargetRefLength {
		return &FieldError{Field: field + ".ref", Reason: ReasonTooLong}
	}
	if _, _, _, err := splitRef(target.Ref); err != nil {
		return &FieldError{Field: field + ".ref", Reason: ReasonMalformed}
	}
	if strings.TrimSpace(target.DesiredState) == "" {
		return &FieldError{Field: field + ".desired_state", Reason: ReasonRequired}
	}
	if len(target.DesiredState) > maxDesiredStateLength {
		return &FieldError{Field: field + ".desired_state", Reason: ReasonTooLong}
	}
	if !effect.ProbeKnown(target.Probe) {
		return &FieldError{Field: field + ".probe", Reason: ReasonUnknown}
	}
	if target.Probe == ProbeEffectivePrivileges {
		return validatePreflightTarget(field, target)
	}
	if _, found := effectClasses[target.EffectClass]; !found {
		return &FieldError{Field: field + ".effect_class", Reason: ReasonUnknown}
	}
	if len(target.Command) > 0 {
		return validateCommand(field, target)
	}
	return nil
}

func validateCommand(field string, target Target) error {
	if target.Probe != ProbeCommandCompleted || target.DesiredState != effect.StateCompleted {
		return &FieldError{Field: field, Reason: ReasonMalformed}
	}
	if len(target.Command) > maxCommandArguments {
		return &FieldError{Field: field + ".command", Reason: ReasonTooLong}
	}
	for index, argument := range target.Command {
		if argument == "" || len(argument) > maxCommandArgument {
			return &FieldError{Field: fmt.Sprintf("%s.command[%d]", field, index), Reason: ReasonMalformed}
		}
		if strings.ContainsAny(argument, "*?[") {
			return &FieldError{Field: fmt.Sprintf("%s.command[%d]", field, index), Reason: ReasonMalformed}
		}
	}
	if len(target.Stdin) > maxCommandStdin {
		return &FieldError{Field: field + ".stdin", Reason: ReasonTooLong}
	}
	return nil
}

func validatePreflightTarget(field string, target Target) error {
	if _, found := effectClasses[target.EffectClass]; !found {
		return &FieldError{Field: field + ".effect_class", Reason: ReasonUnknown}
	}
	service, host, instance, err := splitRef(target.Ref)
	if err != nil || service != PreflightService || instance != PreflightInstance {
		return &FieldError{Field: field + ".ref", Reason: ReasonMalformed}
	}
	if host == "" {
		return &FieldError{Field: field + ".ref", Reason: ReasonMalformed}
	}
	if target.DesiredState != PreflightDesiredState {
		return &FieldError{Field: field + ".desired_state", Reason: ReasonMalformed}
	}
	return nil
}

func detectCycles(steps []Step, known map[string]int) error {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)

	state := make([]int, len(steps))
	var visit func(index int) error
	visit = func(index int) error {
		switch state[index] {
		case visiting:
			return &FieldError{Field: fmt.Sprintf("plan.steps[%d].depends_on", index), Reason: ReasonCycle}
		case visited:
			return nil
		}

		state[index] = visiting
		for dependency, name := range steps[index].DependsOn {
			next, found := known[name]
			if !found {
				return &FieldError{
					Field:  fmt.Sprintf("plan.steps[%d].depends_on[%d]", index, dependency),
					Reason: ReasonUnresolved,
				}
			}
			if err := visit(next); err != nil {
				return err
			}
		}
		state[index] = visited
		return nil
	}

	for index := range steps {
		if err := visit(index); err != nil {
			return err
		}
	}
	return nil
}

func splitRef(ref string) (string, string, string, error) {
	parts := strings.Split(ref, refSeparator)
	if len(parts) != refParts {
		return "", "", "", fmt.Errorf("operation: the target reference %q is not service/host/instance", ref)
	}
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			return "", "", "", fmt.Errorf("operation: the target reference %q carries an empty part", ref)
		}
	}
	return parts[0], parts[1], parts[2], nil
}

func (p Plan) Canonical() ([]byte, error) {
	steps := make([]Step, len(p.Steps))
	for index, step := range p.Steps {
		steps[index] = Step{Name: step.Name}
		if len(step.DependsOn) > 0 {
			steps[index].DependsOn = append(make([]string, 0, len(step.DependsOn)), step.DependsOn...)
		}
		steps[index].Targets = append(make([]Target, 0, len(step.Targets)), step.Targets...)
	}

	encoded, err := json.Marshal(Plan{Steps: steps})
	if err != nil {
		return nil, fmt.Errorf("operation: cannot encode the plan snapshot: %w", err)
	}
	return encoded, nil
}

func (p Plan) TargetCount() int {
	total := 0
	for _, step := range p.Steps {
		total += len(step.Targets)
	}
	return total
}

func digestOf(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

type requestDigestInput struct {
	Scope       string `json:"scope"`
	Kind        string `json:"kind"`
	RequestedBy string `json:"requested_by"`
	PlanDigest  string `json:"plan_digest"`
}

func requestDigest(scope string, kind Kind, requestedBy string, planDigest string) string {
	encoded, _ := json.Marshal(requestDigestInput{
		Scope:       scope,
		Kind:        string(kind),
		RequestedBy: requestedBy,
		PlanDigest:  planDigest,
	})
	return digestOf(encoded)
}

func validKind(kind Kind) bool {
	if kind == "" || len(kind) > maxKindLength {
		return false
	}
	for index, char := range string(kind) {
		lower := char >= 'a' && char <= 'z'
		digit := char >= '0' && char <= '9'
		if lower || digit {
			continue
		}
		if index > 0 && (char == '_' || char == '-') {
			continue
		}
		return false
	}
	return true
}
