package acceptance

import (
	"context"
	"fmt"
	"strings"
)

type State struct {
	Floor    Floor    `json:"floor"`
	Kernel   string   `json:"kernel"`
	SELinux  string   `json:"selinux"`
	Accounts []string `json:"accounts"`
	Units    []string `json:"units"`
	Packages []string `json:"packages"`
	Missing  []string `json:"missing"`
}

func CaptureState(ctx context.Context, host HostTarget) (State, error) {
	state := State{}

	release, err := held(ctx, host, "cat", "/etc/os-release")
	if err != nil {
		return State{}, fmt.Errorf("acceptance: cannot read the host's os-release: %w", err)
	}
	floor, err := ParseFloor(release)
	if err != nil {
		return State{}, err
	}
	state.Floor = floor

	if kernel, err := held(ctx, host, "uname", "-r"); err != nil {
		state.Missing = append(state.Missing, "kernel")
	} else {
		state.Kernel = strings.TrimSpace(kernel)
	}
	if enforce, err := held(ctx, host, "cat", "/sys/fs/selinux/enforce"); err != nil {
		state.SELinux = "not carried"
		state.Missing = append(state.Missing, "selinux")
	} else {
		state.SELinux = map[string]string{"1": "enforcing", "0": "permissive"}[strings.TrimSpace(enforce)]
		if state.SELinux == "" {
			state.SELinux = "unknown"
		}
	}
	state.Accounts = lines(optional(ctx, host, "getent", "passwd"))
	state.Units = lines(optional(ctx, host, "systemctl", "list-unit-files", "--type=service", "--no-legend"))
	state.Packages = lines(optional(ctx, host, "rpm", "-qa", "--qf", "%{NAME}\n"))
	if state.Accounts == nil {
		state.Missing = append(state.Missing, "accounts")
	}
	if state.Units == nil {
		state.Missing = append(state.Missing, "units")
	}
	if state.Packages == nil {
		state.Missing = append(state.Missing, "packages")
	}
	return state, nil
}

func held(ctx context.Context, host HostTarget, argv ...string) (string, error) {
	result, err := host.Exec(ctx, "", nil, argv)
	if err != nil {
		return "", err
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("%s exited %d: %s", strings.Join(argv, " "), result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	return result.Stdout, nil
}

func optional(ctx context.Context, host HostTarget, argv ...string) string {
	text, err := held(ctx, host, argv...)
	if err != nil {
		return ""
	}
	return text
}

func lines(text string) []string {
	named := []string{}
	for _, line := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			named = append(named, trimmed)
		}
	}
	if len(named) == 0 {
		return nil
	}
	return named
}

func accountNames(state State) map[string]bool {
	named := map[string]bool{}
	for _, account := range state.Accounts {
		name, _, _ := strings.Cut(account, ":")
		named[name] = true
	}
	return named
}

func packageNames(state State) map[string]bool {
	named := map[string]bool{}
	for _, name := range state.Packages {
		named[name] = true
	}
	return named
}

func unitNames(state State) map[string]bool {
	named := map[string]bool{}
	for _, unit := range state.Units {
		fields := strings.Fields(unit)
		if len(fields) > 0 {
			named[fields[0]] = true
		}
	}
	return named
}
