package adapter

import (
	"context"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
)

const (
	CodeAdapterNotFound    = "adapter_not_found"
	CodeDuplicateAdapter   = "duplicate_adapter"
	CodeEffectClassMissing = "effect_class_missing"

	ParamRequired = "required"
	ParamPresent  = "present"
)

type Operation string

const (
	OperationInstall   Operation = "install"
	OperationConfigure Operation = "configure"
	OperationObserve   Operation = "observe"
	OperationDrain     Operation = "drain"
	OperationChange    Operation = "change"
	OperationAdopt     Operation = "adopt"
	OperationOffboard  Operation = "offboard"
)

var lifecycleOperations = []Operation{
	OperationInstall,
	OperationConfigure,
	OperationObserve,
	OperationDrain,
	OperationChange,
	OperationAdopt,
	OperationOffboard,
}

func Operations() []Operation {
	operations := make([]Operation, len(lifecycleOperations))
	copy(operations, lifecycleOperations)
	return operations
}

type Request struct {
	Definition definition.Identity
	Service    string
	Role       string
	Instance   string
	Operation  Operation
	Desired    map[string]string
	Observed   string
}

type Observation = observation.Observation

type Refusal struct {
	Code       string            `json:"code"`
	Definition string            `json:"definition,omitempty"`
	Operation  string            `json:"operation,omitempty"`
	Field      string            `json:"field,omitempty"`
	Detail     string            `json:"detail,omitempty"`
	Params     map[string]string `json:"params,omitempty"`
}

func (r *Refusal) Error() string {
	var builder strings.Builder
	builder.WriteString("adapter")
	if r.Definition != "" {
		builder.WriteString(" " + r.Definition)
	}
	if r.Operation != "" {
		builder.WriteString(" " + r.Operation)
	}
	builder.WriteString(": " + r.Code)
	if r.Field != "" {
		builder.WriteString(": " + r.Field)
	}
	if r.Detail != "" {
		builder.WriteString(": " + r.Detail)
	}
	return builder.String()
}

type PolicyRefusal struct {
	Command string
	List    string
}

func (r *PolicyRefusal) Error() string {
	return "adapter: " + effect.RefusalPolicyRefused + ": " + r.Command + " is not admitted by the sudoers list of " + r.List
}

type Action struct {
	Operation    Operation
	Probe        string
	DesiredState string
	EffectClass  string
}

type Prerequisite struct {
	Code        string
	Description string
}

type ActionPortGuard interface {
	ActionPort() (key string, port string)
}

type Target interface {
	Run(ctx context.Context, argv []string, stdin []byte) (Result, error)
}

type Result struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

type ActionRequest struct {
	Request
	Action string
}

type Actioner interface {
	Action(ctx context.Context, request ActionRequest, target Target) (Observation, error)
}

type Adapter interface {
	Identity() definition.Identity
	Actions() []Action
	Install(ctx context.Context, request Request, target Target) (Observation, error)
	Configure(ctx context.Context, request Request, target Target) (Observation, error)
	Observe(ctx context.Context, request Request, target Target) (Observation, error)
	Drain(ctx context.Context, request Request, target Target) (Observation, error)
	Change(ctx context.Context, request Request, target Target) (Observation, error)
	Adopt(ctx context.Context, request Request, target Target) (Observation, error)
	Offboard(ctx context.Context, request Request, target Target) (Observation, error)
	RecoveryPrerequisites(request Request) []Prerequisite
}

func effectClassKnown(class string) bool {
	switch class {
	case effect.EffectSafelyRetransmittable, effect.EffectObserveFirst, effect.EffectNonRetryable:
		return true
	}
	return false
}
