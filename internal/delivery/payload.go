package delivery

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

const (
	findPath            = "/usr/bin/find"
	typeArgument        = "-type"
	fileArgument        = "f"
	configurationPrefix = "etc/"
	unitPrefix          = "systemd/"
	daemonReload        = "daemon-reload"
)

type payloadBundle struct {
	reference distribution.Reference
	roles     []string
}

type payloadInstall struct {
	bundle   payloadBundle
	commands []entry.Entry
}

func (r *session) payload(ctx context.Context) steprun.Result {
	bundles, err := r.payloadBundles()
	if err != nil {
		return refused(err)
	}
	if len(bundles) == 0 {
		return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent, Missing: []string{}}
	}

	attribution := r.service.attribution(r.cluster, r.principal, "")
	installs := make([]payloadInstall, 0, len(bundles))
	for _, bundle := range bundles {
		entries, refusal := r.placedPayload(ctx, bundle.reference)
		if refusal != nil {
			return *refusal
		}
		if err := distribution.VerifyPayloadRecorded(ctx, r.service.db, attribution, r.service.verification, bundle.reference.ID, entries); err != nil {
			return refused(err)
		}
		commands, refusal := payloadCommands(r.service.manifest, bundle, entries)
		if refusal != nil {
			return *refusal
		}
		installs = append(installs, payloadInstall{bundle: bundle, commands: commands})
	}

	for _, install := range installs {
		for _, command := range install.commands {
			if text := command.Text(); !r.List.Admits(text) {
				return r.NotEmitted(text)
			}
			if refusal := r.destinationPresent(ctx, command); refusal != nil {
				return *refusal
			}
		}
	}

	reason := ""
	for _, install := range installs {
		for _, command := range install.commands {
			if _, refusal := r.Privileged(ctx, command); refusal != nil {
				return *refusal
			}
		}
		denial, refusal := r.activate(ctx, install.bundle.reference.ID)
		if refusal != nil {
			return *refusal
		}
		if denial != "" && reason == "" {
			reason = denial
		}
	}

	return steprun.Result{Outcome: effect.OutcomeObserved, Observed: effect.StatePresent, Reason: reason, Missing: []string{}}
}

func (r *session) payloadBundles() ([]payloadBundle, error) {
	bundles := make([]payloadBundle, 0, len(r.host.IntendedRoles))
	positions := make(map[string]int, len(r.host.IntendedRoles))
	for _, role := range r.host.IntendedRoles {
		family, declared := familyOf(r.service.manifest, role.Role)
		if !declared {
			continue
		}
		if position, known := positions[family.Artifact]; known {
			bundles[position].roles = append(bundles[position].roles, role.Role)
			continue
		}
		reference, err := r.service.pinned.Resolve(family.Artifact)
		if err != nil {
			return nil, err
		}
		positions[family.Artifact] = len(bundles)
		bundles = append(bundles, payloadBundle{reference: reference, roles: []string{role.Role}})
	}
	return bundles, nil
}

func (r *session) placedPayload(ctx context.Context, reference distribution.Reference) ([]distribution.Entry, *steprun.Result) {
	listed, err := r.Run(ctx, []string{findPath, reference.PayloadRoot, typeArgument, fileArgument}, nil)
	if err != nil || listed.ExitCode != 0 {
		refusal := steprun.Failed(ReasonPayloadAbsent, effect.RefusalWrongTargetState)
		return nil, &refusal
	}

	prefix := reference.PayloadRoot + "/"
	entries := make([]distribution.Entry, 0, 16)
	for _, path := range strings.Split(listed.Stdout, "\n") {
		if path == "" || !strings.HasPrefix(path, prefix) {
			continue
		}
		content, err := r.Run(ctx, []string{catPath, path}, nil)
		if errors.Is(err, sshroute.ErrForbiddenArgument) {
			refusal := steprun.Failed(ReasonPayloadUnroutable, effect.RefusalWrongTargetState)
			return nil, &refusal
		}
		if err != nil || content.ExitCode != 0 {
			refusal := steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
			return nil, &refusal
		}
		entries = append(entries, distribution.Entry{Path: strings.TrimPrefix(path, prefix), Content: []byte(content.Stdout)})
	}
	return entries, nil
}

func payloadCommands(manifest rolemanifest.Manifest, bundle payloadBundle, entries []distribution.Entry) ([]entry.Entry, *steprun.Result) {
	base := bundle.reference.PayloadRoot
	commands := make([]entry.Entry, 0, len(bundle.roles)+2)

	for _, role := range bundle.roles {
		sources := payloadSources(entries, base, configurationPrefix)
		if len(sources) == 0 {
			continue
		}
		commands = append(commands, installEntry(sources, manifest.ConfigurationPath(bundle.reference.ID, role)+"/"))
	}

	sources := payloadSources(entries, base, unitPrefix)
	if len(sources) == 0 {
		return commands, nil
	}
	units, declared := manifest.Roots.Get(rolemanifest.RootUnits)
	if !declared {
		refusal := steprun.Failed(ReasonUnitUndeclared, effect.RefusalWrongTargetState)
		return nil, &refusal
	}
	commands = append(commands, installEntry(sources, units+"/"))
	return append(commands, entry.Systemctl(daemonReload, "")), nil
}

func installEntry(sources []string, destination string) entry.Entry {
	arguments := make([]string, 0, len(sources)+3)
	arguments = append(arguments, "-m", privilege.ConfigurationMode)
	arguments = append(arguments, sources...)
	return entry.Entry{Command: entry.InstallPath, Arguments: append(arguments, destination)}
}

func payloadSources(entries []distribution.Entry, base, prefix string) []string {
	sources := make([]string, 0, len(entries))
	for _, item := range entries {
		if !strings.HasPrefix(item.Path, prefix) {
			continue
		}
		sources = append(sources, base+"/"+item.Path)
	}
	sort.Strings(sources)
	return sources
}

func (r *session) destinationPresent(ctx context.Context, command entry.Entry) *steprun.Result {
	if command.Command != entry.InstallPath || len(command.Arguments) == 0 {
		return nil
	}
	destination := strings.TrimSuffix(command.Arguments[len(command.Arguments)-1], "/")
	if _, present, err := r.PathState(ctx, destination); err != nil || !present {
		refusal := steprun.Failed(ReasonDestinationAbsent, effect.RefusalWrongTargetState)
		return &refusal
	}
	return nil
}

func (r *session) activate(ctx context.Context, bundleID string) (string, *steprun.Result) {
	input := TransitionInput{
		Cluster:   r.cluster,
		HostID:    r.host.HostID,
		BundleID:  bundleID,
		State:     StateDistributedStaged,
		Principal: r.principal,
	}
	reason, refusal := r.transition(ctx, input)
	if refusal != nil || reason != "" {
		return reason, refusal
	}

	reached, err := r.service.reachedStates(ctx, r.host.HostID, bundleID)
	if err != nil {
		step := steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		return "", &step
	}
	if !reached[StateSelectedActive] {
		return "", nil
	}

	input.State = StateActuallyRunning
	return r.transition(ctx, input)
}

func (r *session) transition(ctx context.Context, input TransitionInput) (string, *steprun.Result) {
	if _, err := r.service.Transition(ctx, input); err != nil {
		var denial *api.Denial
		if errors.As(err, &denial) {
			return denial.Params["reason"], nil
		}
		refusal := steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
		return "", &refusal
	}
	return "", nil
}
