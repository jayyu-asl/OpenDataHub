package component

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/bootstrap"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

const (
	ReasonRouteUnavailable     = "route_unavailable"
	ReasonHostKeyMismatch      = "host_key_mismatch"
	ReasonManagerAccountAbsent = "manager_account_absent"

	runUserPath      = "/usr/sbin/runuser"
	runUserAccount   = "-u"
	runUserSeparator = "--"
	zooKeeperClient  = "/zkCli.sh"
)

var readOnlyZooKeeperVerbs = []string{"listquota", "srvr", "ruok", "conf", "get", "ls"}

type RouteOptions struct {
	List    privilege.List
	KeyPath string
	Port    int
	Dial    steprun.Dialer
}

func RouteTarget(options RouteOptions) TargetBinder {
	dial := options.Dial
	if dial == nil {
		dial = func(ctx context.Context, target sshroute.Target) (steprun.Route, error) {
			return sshroute.Dial(ctx, target)
		}
	}
	return func(ctx context.Context, host inventory.Host) (adapter.Target, error) {
		if options.List.Account == "" {
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonManagerAccountAbsent, "host": host.DNSName})
		}
		signer, refusal := bootstrap.LoadSigner(options.KeyPath)
		if refusal != nil {
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": refusal.Reason, "host": host.DNSName})
		}
		route, err := dial(ctx, sshroute.Target{
			DNSName:     host.DNSName,
			Port:        options.Port,
			User:        options.List.Account,
			Fingerprint: host.SSHHostKeyFingerprint,
			Signer:      signer,
		})
		if err != nil {
			reason := ReasonRouteUnavailable
			if errors.Is(err, sshroute.ErrHostKeyMismatch) {
				reason = ReasonHostKeyMismatch
			}
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": reason, "host": host.DNSName})
		}
		return &routeTarget{runner: steprun.Runner{Route: route, List: options.List}}, nil
	}
}

type routeTarget struct {
	runner steprun.Runner
}

func (t *routeTarget) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	if len(argv) == 0 {
		return adapter.Result{}, &adapter.PolicyRefusal{List: t.runner.List.Account}
	}
	text := strings.Join(argv, " ")
	if t.runner.List.Admits(text) {
		result, refused := t.runner.Privileged(ctx, entry.Entry{Command: argv[0], Arguments: argv[1:]})
		if refused != nil {
			if refused.RefusalKind == effect.RefusalPolicyRefused {
				return adapter.Result{}, &adapter.PolicyRefusal{Command: refused.Command, List: refused.MissingList}
			}
			return adapter.Result{}, fmt.Errorf("component: %s: %s", refused.Reason, refused.Command)
		}
		return resultOf(result), nil
	}
	if !readOnly(argv) {
		return adapter.Result{}, &adapter.PolicyRefusal{Command: text, List: t.runner.List.Account}
	}
	result, err := t.runner.Run(ctx, argv, stdin)
	if err != nil {
		return adapter.Result{}, err
	}
	return resultOf(result), nil
}

func (t *routeTarget) Close() error {
	return t.runner.Route.Close()
}

func resultOf(result sshroute.Result) adapter.Result {
	return adapter.Result{ExitCode: result.ExitCode, Stdout: result.Stdout, Stderr: result.Stderr}
}

func readOnly(argv []string) bool {
	if argv[0] == runUserPath {
		for index, argument := range argv {
			if argument != runUserSeparator || index+2 > len(argv) {
				continue
			}
			if index < 2 || argv[1] != runUserAccount {
				return false
			}
			return readOnly(argv[index+1:])
		}
		return false
	}
	switch baseOf(argv[0]) {
	case "cat", "getent", "nc":
		return true
	case "stat":
		return len(argv) >= 2 && argv[1] == "-c"
	case "test":
		return len(argv) == 3 && argv[1] == "-x"
	}
	if !strings.HasSuffix(argv[0], zooKeeperClient) {
		return false
	}
	for _, argument := range argv[1:] {
		for _, verb := range readOnlyZooKeeperVerbs {
			if argument == verb {
				return true
			}
		}
	}
	return false
}

func baseOf(command string) string {
	if index := strings.LastIndex(command, "/"); index >= 0 {
		return command[index+1:]
	}
	return command
}
