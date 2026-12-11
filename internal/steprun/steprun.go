package steprun

import (
	"context"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

const (
	ReasonEntryNotEmitted   = "entry_not_emitted"
	ReasonPrivilegesMissing = "missing_privileges"
	ReasonListingRefused    = "effective_privileges_unreadable"
	ReasonCommandFailed     = "command_failed"

	getentPath  = "/usr/bin/getent"
	statPath    = "/usr/bin/stat"
	statFormat  = "%U:%G:%a"
	listingArgv = "--list"
	listingText = entry.SudoPath + " " + entry.NonInteractive + " " + listingArgv
)

type Route interface {
	Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error)
	Close() error
}

type Dialer func(ctx context.Context, target sshroute.Target) (Route, error)

type Result struct {
	Outcome     string
	RefusalKind string
	Reason      string
	Probe       string
	Observed    string
	Missing     []string
	Operation   string
	Command     string
	MissingList string
	Stop        bool
}

type Runner struct {
	Route Route
	List  privilege.List
}

func Failed(reason, refusalKind string) Result {
	return Result{
		Outcome:     effect.OutcomeFailed,
		RefusalKind: refusalKind,
		Reason:      reason,
		Missing:     []string{},
		Stop:        true,
	}
}

func PolicyRefused(refused *adapter.PolicyRefusal) Result {
	return Result{
		Outcome:     effect.OutcomeFailed,
		RefusalKind: effect.RefusalPolicyRefused,
		Missing:     []string{refused.Command},
		Command:     refused.Command,
		MissingList: refused.List,
		Stop:        true,
	}
}

func (r *Runner) Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error) {
	return r.Route.Run(ctx, argv, stdin)
}

func (r *Runner) NotEmitted(text string) Result {
	refusal := PolicyRefused(&adapter.PolicyRefusal{Command: text, List: r.List.Account})
	refusal.Reason = ReasonEntryNotEmitted
	return refusal
}

func (r *Runner) Privileged(ctx context.Context, command entry.Entry) (sshroute.Result, *Result) {
	text := command.Text()
	if !r.List.Admits(text) {
		refusal := r.NotEmitted(text)
		return sshroute.Result{}, &refusal
	}

	result, err := r.Run(ctx, command.SudoArgv(), nil)
	if err != nil {
		refusal := Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		return sshroute.Result{}, &refusal
	}
	if result.ExitCode == 0 {
		return result, nil
	}

	refusal := Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
	probe, probeErr := r.Run(ctx, command.PermitProbeArgv(), nil)
	if sshroute.PermitOf(probe, probeErr) == sshroute.PermitDenied {
		refusal = PolicyRefused(&adapter.PolicyRefusal{Command: text, List: r.List.Account})
		refusal.Reason = ReasonPrivilegesMissing
	}
	return result, &refusal
}

func (r *Runner) Listing(ctx context.Context, required []string) (privilege.Comparison, *Result) {
	refused := func(reason string, missing []string) *Result {
		refusal := Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalPolicyRefused,
			Reason:      reason,
			Missing:     missing,
			Command:     listingText,
			MissingList: r.List.Account,
			Stop:        true,
		}
		return &refusal
	}

	result, err := r.Run(ctx, []string{entry.SudoPath, entry.NonInteractive, listingArgv}, nil)
	if err != nil || result.ExitCode != 0 {
		return privilege.Comparison{}, refused(ReasonListingRefused, []string{})
	}

	effective, err := sudoers.ParseListing(result.Stdout)
	if err != nil {
		return privilege.Comparison{}, refused(ReasonListingRefused, []string{})
	}

	comparison := privilege.Compare(r.List.Account, required, effective)
	if !comparison.Covers() {
		return comparison, refused(ReasonPrivilegesMissing, comparison.Lines())
	}
	return comparison, nil
}

func (r *Runner) AccountPresent(ctx context.Context, account string) (bool, []string, error) {
	result, err := r.Run(ctx, []string{getentPath, "passwd", account}, nil)
	if err != nil {
		return false, nil, err
	}
	if result.ExitCode != 0 {
		return false, nil, nil
	}
	return true, strings.Split(strings.TrimSpace(result.Stdout), ":"), nil
}

func (r *Runner) GroupPresent(ctx context.Context, group string) (bool, string, error) {
	result, err := r.Run(ctx, []string{getentPath, "group", group}, nil)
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

func (r *Runner) PathState(ctx context.Context, path string) (string, bool, error) {
	result, err := r.Run(ctx, []string{statPath, "-c", statFormat, path}, nil)
	if err != nil {
		return "", false, err
	}
	if result.ExitCode != 0 {
		return "", false, nil
	}
	return strings.TrimSpace(result.Stdout), true, nil
}
