package agentcommand

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
)

const (
	Kind = attempt.KindAgentCommand

	Probe        = effect.ProbeCommandCompleted
	DesiredState = effect.StateCompleted

	ReasonMalformed  = "command_malformed"
	ReasonFailed     = "command_failed"
	ReasonUnanswered = "command_unanswered"

	StepName = "run-command"

	DefaultInterval = 100 * time.Millisecond
	DefaultTimeout  = 2 * time.Minute

	maxArguments = 64
	maxArgument  = 1024
	maxStdin     = 1 << 16
	maxRefLength = 255
	idBytes      = 8
)

var ErrNoOperations = errors.New("agentcommand: the operation service is not available")

type Failure struct {
	Reason  string
	Command string
}

func (f Failure) Error() string {
	return "agentcommand: " + f.Reason + ": " + f.Command
}

type Options struct {
	Operations *operation.Service
	Attempts   *attempt.Manager
	Interval   time.Duration
	Timeout    time.Duration
}

type Service struct {
	operations *operation.Service
	attempts   *attempt.Manager
	interval   time.Duration
	timeout    time.Duration
}

type Request struct {
	Scope         string
	Hostname      string
	Operation     string
	Argv          []string
	Stdin         []byte
	Actor         string
	Effective     string
	CorrelationID string
}

func New(opts Options) (*Service, error) {
	if opts.Operations == nil {
		return nil, ErrNoOperations
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Service{operations: opts.Operations, attempts: opts.Attempts, interval: interval, timeout: timeout}, nil
}

func (s *Service) Run(ctx context.Context, request Request) (adapter.Result, error) {
	scope := strings.TrimSpace(request.Scope)
	host := strings.TrimSpace(request.Hostname)
	command := strings.TrimSpace(request.Operation)
	if scope == "" || host == "" || command == "" || !literal(request.Argv) || len(request.Stdin) > maxStdin {
		return adapter.Result{}, Failure{Reason: ReasonMalformed, Command: strings.Join(request.Argv, " ")}
	}

	submission := operation.Submission{
		Scope:          scope,
		IdempotencyKey: idempotencyKey(request),
		Kind:           Kind,
		Plan: operation.Plan{Steps: []operation.Step{{
			Name: StepName,
			Targets: []operation.Target{{
				Ref:          targetRef(request),
				DesiredState: DesiredState,
				Probe:        Probe,
				EffectClass:  operation.EffectNonRetryable,
				Command:      request.Argv,
				Stdin:        string(request.Stdin),
			}},
		}}},
		Actor:         request.Actor,
		Effective:     request.Effective,
		CorrelationID: request.CorrelationID,
	}
	submitted, err := s.operations.Submit(ctx, submission)
	if err != nil {
		return adapter.Result{}, err
	}

	intent, answered := s.await(ctx, scope, submitted.Operation.ID)
	if !answered {
		s.cancel(scope, submitted.Operation.ID, request)
		return adapter.Result{}, Failure{Reason: ReasonUnanswered, Command: strings.Join(request.Argv, " ")}
	}
	return resultOf(intent, strings.Join(request.Argv, " "))
}

func (s *Service) await(ctx context.Context, scope, operationID string) (operation.TargetIntent, bool) {
	deadline := time.NewTimer(s.timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		intent, terminal, err := s.intent(ctx, scope, operationID)
		if err == nil && terminal {
			return intent, true
		}
		select {
		case <-ctx.Done():
			return operation.TargetIntent{}, false
		case <-deadline.C:
			return operation.TargetIntent{}, false
		case <-ticker.C:
		}
	}
}

func (s *Service) intent(ctx context.Context, scope, operationID string) (operation.TargetIntent, bool, error) {
	record, err := s.operations.Get(ctx, scope, operationID)
	if err != nil {
		return operation.TargetIntent{}, false, err
	}
	for _, step := range record.Steps {
		for _, intent := range step.Intents {
			switch intent.State {
			case attempt.IntentCompleted, attempt.IntentFailed, attempt.IntentCancelled:
				return intent, true, nil
			}
		}
	}
	return operation.TargetIntent{}, false, nil
}

func (s *Service) cancel(scope, operationID string, request Request) {
	if s.attempts == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), DefaultTimeout)
	defer cancel()
	_ = s.attempts.Cancel(ctx, attempt.CancelInput{
		Scope:         scope,
		OperationID:   operationID,
		Actor:         request.Actor,
		Effective:     request.Effective,
		CorrelationID: request.CorrelationID,
	})
}

func resultOf(intent operation.TargetIntent, command string) (adapter.Result, error) {
	switch intent.State {
	case attempt.IntentFailed:
		if intent.RefusalKind == effect.RefusalPolicyRefused {
			return adapter.Result{}, &adapter.PolicyRefusal{Command: intent.RefusalCommand, List: intent.RefusalMissingList}
		}
		return adapter.Result{}, Failure{Reason: ReasonFailed, Command: command}
	case attempt.IntentCompleted:
		for _, reading := range intent.Observations {
			if reading.ID != intent.DecidingObservationID {
				continue
			}
			return adapter.Result{ExitCode: int(reading.ExitStatus), Stdout: reading.Stdout, Stderr: reading.Stderr}, nil
		}
	}
	return adapter.Result{}, Failure{Reason: ReasonUnanswered, Command: command}
}

func targetRef(request Request) string {
	return string(Kind) + "/" + strings.TrimSpace(request.Hostname) + "/" + commandID(request)
}

func commandID(request Request) string {
	encoded, err := json.Marshal(map[string]any{
		"command": request.Operation,
		"host":    request.Hostname,
		"argv":    request.Argv,
		"stdin":   string(request.Stdin),
	})
	if err != nil {
		return ""
	}
	return digestOf(encoded)[:idBytes*2]
}

func idempotencyKey(request Request) string {
	key := strings.TrimSpace(request.Operation) + ":" + commandID(request)
	if len(key) <= maxRefLength {
		return key
	}
	return key[:maxRefLength]
}

func literal(argv []string) bool {
	if len(argv) == 0 || len(argv) > maxArguments {
		return false
	}
	for _, argument := range argv {
		if argument == "" || len(argument) > maxArgument || strings.ContainsAny(argument, "*?[") {
			return false
		}
	}
	return true
}

func digestOf(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}
