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
	staged   bool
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
		reached, err := r.service.reachedStates(ctx, r.host.HostID, bundle.reference.ID)
		if err != nil {
			return refused(err)
		}
		entries, err := r.service.mediaEntries(bundle.reference.Directory)
		if err != nil {
			failed := steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
			return failed
		}
		observed, refusal := r.placedPayload(ctx, bundle.reference)
		if refusal != nil {
			return *refusal
		}
		if err := distribution.VerifyPlacedRecorded(ctx, r.service.db, attribution, r.service.verification, bundle.reference.ID, entries, observed); err != nil {
			return refused(err)
		}
		commands, refusal := payloadCommands(r.service.manifest, bundle, entries)
		if refusal != nil {
			return *refusal
		}
		installs = append(installs, payloadInstall{bundle: bundle, commands: commands, staged: reached[StateDistributedStaged]})
	}

	for _, install := range installs {
		for _, command := range install.commands {
			if refusal := r.destinationPresent(ctx, command); refusal != nil {
				return *refusal
			}
		}
	}

	reason := ""
	for _, install := range installs {
		if !install.staged {
			for _, command := range install.commands {
				if refusal := r.apply(ctx, command.Argv()); refusal != nil {
					return *refusal
				}
			}
			r.unchanged = false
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

func (r *session) placedPayload(ctx context.Context, reference distribution.Reference) ([]distribution.Observed, *steprun.Result) {
	listed, refusal := r.run(ctx, []string{findPath, reference.PayloadRoot, typeArgument, fileArgument}, nil)
	if refusal != nil {
		return nil, refusal
	}
	if listed.ExitCode != 0 {
		absent := steprun.Failed(ReasonPayloadAbsent, effect.RefusalWrongTargetState)
		return nil, &absent
	}

	prefix := reference.PayloadRoot + "/"
	observed := make([]distribution.Observed, 0, 16)
	for _, path := range strings.Split(listed.Stdout, "\n") {
		if path == "" || !strings.HasPrefix(path, prefix) {
			continue
		}
		summed, refusal := r.run(ctx, []string{sha256sumPath, path}, nil)
		if refusal != nil {
			return nil, refusal
		}
		digest, readable := digestOf(summed.Stdout)
		if summed.ExitCode != 0 || !readable {
			failed := steprun.Failed(ReasonCommandFailed, effect.RefusalCommandFailed)
			return nil, &failed
		}
		observed = append(observed, distribution.Observed{Path: path, Digest: digest})
	}
	return observed, nil
}

func payloadCommands(manifest rolemanifest.Manifest, bundle payloadBundle, entries []distribution.Entry) ([]entry.Entry, *steprun.Result) {
	base := bundle.reference.PayloadRoot
	sources := payloadSources(entries, base, configurationPrefix)
	commands := make([]entry.Entry, 0, len(sources)*len(bundle.roles)+len(sources)+2)

	for _, role := range bundle.roles {
		destination := manifest.ConfigurationPath(bundle.reference.ID, role) + "/"
		for _, source := range sources {
			commands = append(commands, installEntry(source, destination))
		}
	}

	units, declared := manifest.Roots.Get(rolemanifest.RootUnits)
	if !declared {
		if len(sources) == 0 {
			return commands, nil
		}
		refusal := steprun.Failed(ReasonUnitUndeclared, effect.RefusalWrongTargetState)
		return nil, &refusal
	}
	unitFiles := payloadSources(entries, base, unitPrefix)
	if len(unitFiles) == 0 {
		return commands, nil
	}
	for _, source := range unitFiles {
		commands = append(commands, installEntry(source, units+"/"))
	}
	return append(commands, entry.Systemctl(daemonReload, "")), nil
}

func installEntry(source, destination string) entry.Entry {
	return entry.Entry{
		Command:   entry.InstallPath,
		Arguments: []string{"-m", privilege.ConfigurationMode, source, destination},
	}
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
	state, refusal := r.run(ctx, []string{statPath, "-c", statFormat, destination}, nil)
	if refusal != nil {
		return refusal
	}
	if state.ExitCode != 0 || state.Stdout == "" {
		absent := steprun.Failed(ReasonDestinationAbsent, effect.RefusalWrongTargetState)
		return &absent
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
