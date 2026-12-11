package agentclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/allowlist"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
)

const (
	patroniAddress    = "http://127.0.0.1:8008/patroni"
	PatroniAddressEnv = "ODH_PATRONI_ADDRESS"
	commandTimeout    = 2 * time.Minute
	patroniTimeout    = 10 * time.Second
	observedLimit     = 200
	outputLimit       = 8 << 10
	errorDigestHead   = "native_error="
)

type commandRunner func(ctx context.Context, stdin []byte, path string, arguments ...string) (string, string, error)

type Exit struct {
	Status int32
}

func (e Exit) Error() string {
	return "exit status " + strconv.Itoa(int(e.Status))
}

type Executor struct {
	PatroniAddress string
	Admission      privilege.Admission
	Run            commandRunner
	Get            func(ctx context.Context, address string) ([]byte, error)
}

type Worked struct {
	RefusalKind         string
	Probe               string
	ObservedState       string
	MissingPrivileges   []string
	Operation           string
	Command             string
	MissingList         string
	EffectivePrivileges []string
	ExitStatus          int32
	Stdout              []byte
	Stderr              []byte
	StdoutTruncated     bool
	StderrTruncated     bool
}

func (e Executor) Execute(ctx context.Context, work *agentv1.Effect, probe string) Worked {
	control, refusal := e.admit(work, probe)
	if refusal != nil {
		return *refusal
	}

	if work.GetKind() == effect.KindPrivilegeList {
		return e.listing(ctx, probe)
	}
	if work.GetKind() == effect.KindRunCommand {
		return e.runCommand(ctx, work, probe)
	}

	if _, err := e.act(ctx, control); err != nil {
		return e.actFailure(work, control, err)
	}

	observed, err := e.observe(ctx, work, probe)
	if err != nil {
		return e.observeFailure(work, control, err)
	}
	worked := measured(work.GetKind(), probe, observed)
	if worked.RefusalKind != "" {
		worked.Operation = effect.KindName(work.GetKind())
		worked.Command = attempted(control)
	}
	return worked
}

func (e Executor) Observe(ctx context.Context, work *agentv1.Effect, probe string) Worked {
	_, refusal := e.admit(work, probe)
	if refusal != nil {
		return *refusal
	}

	if work.GetKind() == effect.KindPrivilegeList {
		return e.listing(ctx, probe)
	}
	if work.GetKind() == effect.KindRunCommand {
		return Worked{Probe: probe}
	}

	observed, err := e.observe(ctx, work, probe)
	if err != nil {
		return Worked{Probe: probe}
	}
	return measured(work.GetKind(), probe, observed)
}

func measured(kind agentv1.EffectKind, probe, observed string) Worked {
	worked := Worked{Probe: probe, ObservedState: observed}
	if kind != effect.KindProbe && !effect.ProbeSatisfied(probe, observed) {
		worked.RefusalKind = effect.RefusalWrongTargetState
	}
	return worked
}

func (e Executor) admit(work *agentv1.Effect, probe string) (privilege.Control, *Worked) {
	if work == nil || work.GetKind() == effect.KindUnspecified {
		return privilege.Control{}, unknownRefusal(work, probe, "unknown_effect")
	}
	if !effect.ProbeKnown(probe) {
		return privilege.Control{}, unknownRefusal(work, probe, "unknown_probe")
	}

	verb, _ := effect.SystemctlVerb(work.GetKind())
	switch work.GetKind() {
	case effect.KindUnitStart, effect.KindUnitStop, effect.KindUnitRestart:
		control, admitted := e.Admission.UnitControl(verb, work.GetUnit())
		if !admitted || work.GetTarget() != "" {
			return privilege.Control{}, policyRefusal(work, probe, refusedTarget(work))
		}
		return control, nil
	case effect.KindActuatorStart, effect.KindActuatorStop:
		control, admitted := e.Admission.ActuatorControl(verb, work.GetUnit())
		if !admitted || work.GetTarget() != "" {
			return privilege.Control{}, policyRefusal(work, probe, refusedTarget(work))
		}
		return control, nil
	case effect.KindProbe:
		if !e.Admission.Declares(work.GetUnit()) || work.GetTarget() != "" {
			return privilege.Control{}, policyRefusal(work, probe, refusedTarget(work))
		}
		return privilege.Control{}, nil
	case effect.KindPatroniCall:
		if work.GetTarget() != effect.PatroniTarget {
			return privilege.Control{}, policyRefusal(work, probe, work.GetTarget())
		}
		return privilege.Control{}, nil
	case effect.KindPrivilegeList:
		if probe != effect.ProbeEffectivePrivileges || work.GetUnit() != "" || work.GetTarget() != "" {
			return privilege.Control{}, policyRefusal(work, probe, refusedTarget(work))
		}
		return privilege.Control{}, nil
	case effect.KindRunCommand:
		if probe != effect.ProbeCommandCompleted || work.GetUnit() != "" || work.GetTarget() != "" {
			return privilege.Control{}, policyRefusal(work, probe, refusedTarget(work))
		}
		return privilege.Control{}, nil
	default:
		return privilege.Control{}, unknownRefusal(work, probe, "unknown_effect")
	}
}

func refusedTarget(work *agentv1.Effect) string {
	if work.GetTarget() != "" {
		return work.GetTarget()
	}
	return work.GetUnit()
}

func unknownRefusal(work *agentv1.Effect, probe, observed string) *Worked {
	return &Worked{
		RefusalKind:   effect.RefusalPolicyRefused,
		Probe:         probe,
		ObservedState: observed,
		Operation:     effect.KindName(work.GetKind()),
	}
}

func policyRefusal(work *agentv1.Effect, probe, refused string) *Worked {
	observed := "refused_target"
	if len(refused) > observedLimit {
		observed = "refused_target=" + digest([]byte(refused))
	}
	return &Worked{
		RefusalKind:   effect.RefusalPolicyRefused,
		Probe:         probe,
		ObservedState: observed,
		Operation:     effect.KindName(work.GetKind()),
	}
}

func (e Executor) listing(ctx context.Context, probe string) Worked {
	argv := entry.ListArgv()
	callCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	stdout, stderr, err := e.runner()(callCtx, nil, argv[0], argv[1:]...)
	if err != nil {
		if sudoers.Refused(stderr) {
			return Worked{Probe: probe, ObservedState: effect.StateNoEffectivePrivileges}
		}
		return Worked{
			RefusalKind:   effect.RefusalCommandFailed,
			Probe:         probe,
			ObservedState: errorDigestHead + digest([]byte(nativeError("sudo -n -l", stderr, err).Error())),
			Operation:     effect.KindName(effect.KindPrivilegeList),
		}
	}

	parsed, parseErr := sudoers.ParseListing(stdout)
	if parseErr != nil {
		return Worked{Probe: probe, ObservedState: effect.StateListingUnreadable}
	}
	admitted := parsed.Admitted()
	if len(admitted) == 0 {
		return Worked{Probe: probe, ObservedState: effect.StateNoEffectivePrivileges}
	}
	return Worked{Probe: probe, ObservedState: effect.StateListed, EffectivePrivileges: admitted}
}

func (e Executor) runCommand(ctx context.Context, work *agentv1.Effect, probe string) Worked {
	argv := work.GetArgv()
	if len(argv) == 0 {
		return e.commandFailure(probe, "no command")
	}
	text := strings.Join(argv, " ")
	command, granted := e.Admission.Command(argv)
	if !granted && !allowlist.ReadOnly(argv) {
		return commandRefusal(probe, text, e.Admission.Account)
	}

	runArgv := argv
	if granted {
		runArgv = entry.Entry{Command: argv[0], Arguments: argv[1:], RunAs: command.Entry.RunAs}.SudoArgv()
	}
	callCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	stdout, stderr, err := e.runner()(callCtx, work.GetStdin(), runArgv[0], runArgv[1:]...)

	if granted && sudoers.Refused(stderr) {
		worked := commandRefusal(probe, text, e.Admission.Account)
		worked.MissingPrivileges = []string{text}
		return worked
	}
	status, ran := exitStatus(err)
	if err != nil && !ran {
		return e.commandFailure(probe, nativeError(text, stderr, err).Error())
	}
	worked := Worked{Probe: probe, ObservedState: effect.StateCompleted, ExitStatus: status}
	worked.Stdout, worked.StdoutTruncated = boundedOutput(stdout)
	worked.Stderr, worked.StderrTruncated = boundedOutput(stderr)
	return worked
}

func (e Executor) commandFailure(probe, message string) Worked {
	return Worked{
		RefusalKind:   effect.RefusalCommandFailed,
		Probe:         probe,
		ObservedState: errorDigestHead + digest([]byte(message)),
		Operation:     effect.KindName(effect.KindRunCommand),
	}
}

func commandRefusal(probe, command, list string) Worked {
	observed := "refused_target"
	if len(command) > observedLimit {
		observed = "refused_target=" + digest([]byte(command))
	}
	return Worked{
		RefusalKind:   effect.RefusalPolicyRefused,
		Probe:         probe,
		ObservedState: observed,
		Operation:     effect.KindName(effect.KindRunCommand),
		Command:       command,
		MissingList:   list,
	}
}

func exitStatus(err error) (int32, bool) {
	var exited Exit
	if !errors.As(err, &exited) {
		return 0, false
	}
	return exited.Status, true
}

func boundedOutput(content string) ([]byte, bool) {
	if len(content) <= outputLimit {
		return []byte(content), false
	}
	cut := outputLimit
	for dropped := 0; dropped < utf8.UTFMax && cut > 0; dropped++ {
		if last, size := utf8.DecodeLastRuneInString(content[:cut]); last != utf8.RuneError || size > 1 {
			break
		}
		cut--
	}
	return []byte(content[:cut]), true
}

func (e Executor) act(ctx context.Context, control privilege.Control) (string, error) {
	if control.Unit == "" {
		return "", nil
	}
	callCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	argv := control.SudoArgv()
	stdout, stderr, err := e.runner()(callCtx, nil, argv[0], argv[1:]...)
	if err != nil {
		return "", nativeError(control.Text(), stderr, err)
	}
	return stdout, nil
}

func (e Executor) observe(ctx context.Context, work *agentv1.Effect, probe string) (string, error) {
	switch probe {
	case effect.ProbePatroniLeader, effect.ProbePatroniReplica:
		return e.patroniRole(ctx)
	}
	callCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	stdout, stderr, err := e.runner()(callCtx, nil, effect.SystemctlPath, "is-active", work.GetUnit())
	observed := trimObserved(stdout)
	if observed != "" {
		return observed, nil
	}
	if err != nil {
		return "", nativeError("is-active "+work.GetUnit(), stderr, err)
	}
	return observed, nil
}

func (e Executor) patroniRole(ctx context.Context) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, patroniTimeout)
	defer cancel()
	address := e.PatroniAddress
	if address == "" {
		address = patroniAddress
	}
	body, err := e.fetcher()(callCtx, address)
	if err != nil {
		return "", fmt.Errorf("patroni request failed: %w", err)
	}
	var document struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(body, &document); err != nil {
		return "", fmt.Errorf("patroni response is not readable: %w", err)
	}
	return strings.ToLower(strings.TrimSpace(document.Role)), nil
}

func (e Executor) actFailure(work *agentv1.Effect, control privilege.Control, err error) Worked {
	worked := e.observeFailure(work, control, err)
	if attempted(control) == "" || !sudoDenied(err) {
		return worked
	}
	worked.RefusalKind = effect.RefusalPolicyRefused
	worked.MissingPrivileges = []string{worked.Command}
	worked.MissingList = control.Account
	return worked
}

func (e Executor) observeFailure(work *agentv1.Effect, control privilege.Control, err error) Worked {
	return Worked{
		RefusalKind:   effect.RefusalCommandFailed,
		ObservedState: errorDigestHead + digest([]byte(err.Error())),
		Operation:     effect.KindName(work.GetKind()),
		Command:       attempted(control),
	}
}

func attempted(control privilege.Control) string {
	if control.Unit == "" {
		return ""
	}
	return control.Text()
}

func (e Executor) runner() commandRunner {
	if e.Run != nil {
		return e.Run
	}
	return runCommand
}

func (e Executor) fetcher() func(ctx context.Context, address string) ([]byte, error) {
	if e.Get != nil {
		return e.Get
	}
	return getHTTP
}

func runCommand(ctx context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	command := exec.CommandContext(ctx, path, arguments...)
	command.Env = append(os.Environ(), "LC_ALL=C")
	if len(stdin) > 0 {
		command.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr strings.Builder
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	if err != nil {
		var exited *exec.ExitError
		if errors.As(err, &exited) {
			return stdout.String(), stderr.String(), Exit{Status: int32(exited.ExitCode())}
		}
		return stdout.String(), stderr.String(), err
	}
	return stdout.String(), stderr.String(), nil
}

func getHTTP(ctx context.Context, address string) ([]byte, error) {
	client := &http.Client{Timeout: patroniTimeout}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("patroni responded with status %d", response.StatusCode)
	}
	return io.ReadAll(io.LimitReader(response.Body, 1<<16))
}

type nativeFailure struct {
	command string
	message string
}

func (f nativeFailure) Error() string {
	return f.command + ": " + f.message
}

func nativeError(command, stderr string, err error) error {
	message := strings.TrimSpace(stderr)
	if message == "" {
		message = err.Error()
	}
	return nativeFailure{command: command, message: message}
}

func sudoDenied(err error) bool {
	var failure nativeFailure
	if !errors.As(err, &failure) {
		return false
	}
	return sudoers.Refused(failure.message)
}

func trimObserved(stdout string) string {
	observed := strings.ToLower(strings.TrimSpace(stdout))
	if len(observed) > observedLimit {
		return observed[:observedLimit]
	}
	return observed
}

func digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}
