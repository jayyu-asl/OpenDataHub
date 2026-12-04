package delivery

import (
	"context"
	"errors"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/bootstrap"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

const (
	statPath       = "/usr/bin/stat"
	sha256sumPath  = "/usr/bin/sha256sum"
	rpmPath        = "/usr/bin/rpm"
	statFormat     = "%U:%G:%a"
	queryArgument  = "--query"
	propertyPrefix = "--property="
)

func (s *Service) openRoute(ctx context.Context, host inventory.Host) (Route, error) {
	signer, refusal := bootstrap.LoadSigner(s.keyPath)
	if refusal != nil {
		return nil, api.Deny(api.CodeConflict, map[string]string{"reason": refusal.Reason, "component": "delivery"})
	}
	route, err := s.dial(ctx, sshroute.Target{
		DNSName:     host.DNSName,
		Port:        s.port,
		User:        s.manifest.Principals[privilege.PrincipalA].Account,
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
	return route, nil
}

func (s *Service) payloadStaged(ctx context.Context, host inventory.Host, reference distribution.Reference) (bool, error) {
	route, err := s.openRoute(ctx, host)
	if err != nil {
		return false, err
	}
	defer func() { _ = route.Close() }()

	result, err := route.Run(ctx, []string{statPath, "-c", statFormat, reference.PayloadRoot}, nil)
	if err != nil {
		return false, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonRouteUnavailable, "host": host.DNSName})
	}
	return result.ExitCode == 0, nil
}

func (s *Service) observedRuntime(ctx context.Context, host inventory.Host, bundleID string) ([]RunningUnit, error) {
	units, err := bundleUnits(s.manifest, host.IntendedRoles, bundleID)
	if err != nil {
		return nil, err
	}
	if len(units) == 0 {
		return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonUnitUndeclared, "bundle": bundleID})
	}

	route, err := s.openRoute(ctx, host)
	if err != nil {
		return nil, err
	}
	defer func() { _ = route.Close() }()

	observed := make([]RunningUnit, 0, len(units))
	for _, unit := range units {
		shown, err := route.Run(ctx, []string{
			effect.SystemctlPath, "show", unit,
			propertyPrefix + "ActiveState",
			propertyPrefix + "MainPID",
			propertyPrefix + "ExecStart",
		}, nil)
		if err != nil || shown.ExitCode != 0 {
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonUnitNotRunning, "unit": unit})
		}
		properties := properties(shown.Stdout)
		if properties["ActiveState"] != effect.StateActive {
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonUnitNotRunning, "unit": unit})
		}
		executable := execStartPath(properties["ExecStart"])
		if executable == "" {
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonUnitNotRunning, "unit": unit})
		}
		summed, err := route.Run(ctx, []string{sha256sumPath, executable}, nil)
		if err != nil || summed.ExitCode != 0 {
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonCommandFailed, "unit": unit})
		}
		digest, ok := digestOf(summed.Stdout)
		if !ok {
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonCommandFailed, "unit": unit})
		}
		observed = append(observed, RunningUnit{
			Unit:      unit,
			ExecStart: executable,
			Digest:    digest,
			MainPID:   properties["MainPID"],
		})
	}
	return observed, nil
}

func bundleUnits(manifest rolemanifest.Manifest, intended []inventory.IntendedRole, bundleID string) ([]string, error) {
	units := make([]string, 0, len(intended))
	for _, role := range intended {
		family, declared := familyOf(manifest, role.Role)
		if !declared {
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonUnitUndeclared, "role": role.Role})
		}
		if family.Artifact != bundleID {
			continue
		}
		unit := unitOf(manifest, role)
		if unit == "" {
			return nil, api.Deny(api.CodeConflict, map[string]string{"reason": ReasonUnitUndeclared, "role": role.Role})
		}
		units = append(units, unit)
	}
	return units, nil
}

func familyOf(manifest rolemanifest.Manifest, role string) (rolemanifest.Family, bool) {
	for _, family := range manifest.Families {
		for _, declared := range family.Roles {
			if declared.Role == role {
				return family, true
			}
		}
	}
	return rolemanifest.Family{}, false
}

func unitOf(manifest rolemanifest.Manifest, role inventory.IntendedRole) string {
	if instance, declared := manifest.RoleInstance(role.Role, role.Instance); declared {
		return instance.Unit
	}
	for _, variable := range manifest.VariableCountRoles() {
		if variable.Role == role.Role {
			return effect.RoleUnitName(role.Role, role.Instance)
		}
	}
	return ""
}

func properties(output string) map[string]string {
	read := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		name, value, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found || name == "" {
			continue
		}
		if _, declared := read[name]; !declared {
			read[name] = value
		}
	}
	return read
}

func execStartPath(value string) string {
	_, rest, found := strings.Cut(value, "path=")
	if !found {
		return ""
	}
	path, _, _ := strings.Cut(rest, " ")
	return strings.TrimSpace(path)
}

func digestOf(output string) (string, bool) {
	fields := strings.Fields(trimSpace(output))
	if len(fields) == 0 || len(fields[0]) != 64 {
		return "", false
	}
	return "sha256:" + fields[0], true
}
