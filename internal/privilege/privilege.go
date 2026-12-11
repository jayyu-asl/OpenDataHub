package privilege

import (
	"fmt"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	SudoersDirectory  = "/etc/sudoers.d"
	ConfigurationMode = "0644"

	artifactComponentBundle = "component_bundle"
)

var controlVerbs = []string{"start", "stop", "restart"}

var actuatorVerbs = []string{"start", "stop"}

type Bundle struct {
	Identity    string
	PayloadRoot string
}

type Resolver func(artifact string) (Bundle, error)

const ShapeIdentity = "*"

func DistributionResolver(pinned distribution.Manifest) Resolver {
	return func(artifact string) (Bundle, error) {
		reference, err := pinned.Resolve(artifact)
		if err != nil {
			return Bundle{}, err
		}
		return Bundle{Identity: reference.Directory, PayloadRoot: pinned.PayloadRoot}, nil
	}
}

type Entry struct {
	Command entry.Entry
}

func (e Entry) Text() string {
	return e.Command.Text()
}

func (e Entry) Argv() []string {
	return e.Command.Argv()
}

func (e Entry) Note() string {
	return e.Command.Note
}

type List struct {
	key     string
	Account string
	Entries []Entry
	Sudoers string
	Notes   string
}

func (l List) Line(item Entry) string {
	return l.Account + " ALL=(" + item.Command.RunAsTarget() + ") NOPASSWD: " + item.Command.SudoText()
}

type Unit struct {
	Unit      string
	Path      string
	Account   string
	ExecStart string
	Content   string
}

type Emitted struct {
	Lists []List
	Units []Unit
}

type File struct {
	Path    string
	Content string
}

func (e Emitted) Files() []File {
	files := make([]File, 0, len(e.Lists)*2+len(e.Units))
	for _, list := range e.Lists {
		files = append(files,
			File{Path: SudoersDirectory + "/" + list.Account, Content: list.Sudoers},
			File{Path: SudoersDirectory + "/" + list.Account + ".md", Content: list.Notes},
		)
	}
	for _, unit := range e.Units {
		files = append(files, File{Path: unit.Path, Content: unit.Content})
	}
	return files
}

type builder struct {
	manifest rolemanifest.Manifest
	resolve  Resolver
	bundles  map[string]Bundle
	seen     map[string]bool
	lists    map[string][]Entry
	units    []Unit
	shape    bool
}

func DeclaredFamilyInstallation(manifest rolemanifest.Manifest) ([]entry.Entry, error) {
	b := &builder{
		manifest: manifest,
		bundles:  make(map[string]Bundle),
		seen:     make(map[string]bool),
		lists:    make(map[string][]Entry, 2),
	}
	for _, family := range manifest.Families {
		if err := b.familyInstallation(family); err != nil {
			return nil, err
		}
	}
	entries := make([]entry.Entry, 0, len(b.lists[rolemanifest.Agent]))
	for _, item := range b.lists[rolemanifest.Agent] {
		entries = append(entries, item.Command)
	}
	return entries, nil
}

func Emit(manifest rolemanifest.Manifest, resolve Resolver) (Emitted, error) {
	return emit(manifest, resolve, false)
}

func emit(manifest rolemanifest.Manifest, resolve Resolver, shape bool) (Emitted, error) {
	if resolve == nil {
		return Emitted{}, refuse(RuleUnresolvedArtifact, "no artifact reference resolver was supplied")
	}
	b := &builder{
		manifest: manifest,
		resolve:  resolve,
		bundles:  make(map[string]Bundle, len(manifest.Artifacts)),
		seen:     make(map[string]bool),
		lists:    make(map[string][]Entry, 2),
		shape:    shape,
	}
	if err := b.installation(); err != nil {
		return Emitted{}, err
	}
	if err := b.agentList(); err != nil {
		return Emitted{}, err
	}
	if !shape {
		if err := b.agentCommands(); err != nil {
			return Emitted{}, err
		}
		if err := b.actuatorUnits(); err != nil {
			return Emitted{}, err
		}
	}
	if err := b.audit(); err != nil {
		return Emitted{}, err
	}
	return b.emitted(), nil
}

func agentShape(manifest rolemanifest.Manifest) (Emitted, error) {
	payload, declared := manifest.Roots.Get(rolemanifest.RootPayload)
	if !declared {
		return Emitted{}, refuse(RuleForbiddenDestination, "the manifest declares no payload root")
	}
	return emit(manifest, func(string) (Bundle, error) {
		return Bundle{PayloadRoot: payload, Identity: ShapeIdentity}, nil
	}, true)
}

func (b *builder) emitted() Emitted {
	emitted := Emitted{Units: b.units}
	for _, key := range []string{rolemanifest.Manager, rolemanifest.Agent} {
		entries := b.lists[key]
		if entries == nil {
			entries = []Entry{}
		}
		list := List{
			key:     key,
			Account: b.account(key),
			Entries: entries,
		}
		list.Sudoers = renderSudoers(list)
		list.Notes = renderNotes(list)
		emitted.Lists = append(emitted.Lists, list)
	}
	return emitted
}

func renderSudoers(list List) string {
	lines := make([]string, 0, len(list.Entries)+1)
	lines = append(lines, "Defaults:"+list.Account+" !requiretty")
	for _, item := range list.Entries {
		lines = append(lines, list.Line(item))
	}
	return strings.Join(lines, "\n") + "\n"
}

func renderNotes(list List) string {
	lines := make([]string, 0, len(list.Entries)+4)
	lines = append(lines,
		"# Effect notes for the "+list.key+"'s list ("+SudoersDirectory+"/"+list.Account+")",
		"#",
		"# One line per entry in "+SudoersDirectory+"/"+list.Account+", in the same order.",
		"",
	)
	for _, item := range list.Entries {
		lines = append(lines, "- `"+item.Text()+"` — "+item.Note())
	}
	return strings.Join(lines, "\n") + "\n"
}

func (b *builder) account(key string) string {
	return b.manifest.Accounts[key].Name
}

func (b *builder) add(key string, command entry.Entry) {
	seen := key + "\x00" + command.Text() + "\x00" + command.RunAs
	if b.seen[seen] {
		return
	}
	b.seen[seen] = true
	b.lists[key] = append(b.lists[key], Entry{Command: command})
}

func (b *builder) addInstallation(command entry.Entry) {
	b.add(rolemanifest.Manager, command)
	b.add(rolemanifest.Agent, command)
}

func (b *builder) root(name string) (string, error) {
	path, declared := b.manifest.Roots.Get(name)
	if !declared {
		return "", refuse(RuleForbiddenDestination, "the manifest declares no %s root", name)
	}
	return path, nil
}

func (b *builder) installation() error {
	for _, family := range b.manifest.Families {
		if err := b.familyInstallation(family); err != nil {
			return err
		}
	}
	if err := b.managementInstallation(); err != nil {
		return err
	}
	if err := b.configurationDistribution(); err != nil {
		return err
	}
	if err := b.payloadInstallation(); err != nil {
		return err
	}
	if err := b.unitInstallation(); err != nil {
		return err
	}
	if err := b.packageInstallation(); err != nil {
		return err
	}
	return b.bootstrapInstallation()
}

func (b *builder) bootstrapInstallation() error {
	bootstrap := b.manifest.Bootstrap
	agent := b.manifest.Accounts[rolemanifest.Agent]

	b.add(rolemanifest.Manager, entry.Entry{
		Command:   entry.GroupaddPath,
		Arguments: []string{"--system", agent.Group},
		Note:      fmt.Sprintf("Creates the %s system group when it is absent.", agent.Group),
	})
	b.add(rolemanifest.Manager, entry.Entry{
		Command: entry.UseraddPath,
		Arguments: []string{
			"--system", "--no-create-home", "--gid", agent.Group,
			"--home-dir", agent.Home, "--shell", entry.NologinShell, agent.Name,
		},
		Note: fmt.Sprintf("Creates the non-root %s system account with home %s and no login shell when it is absent.", agent.Name, agent.Home),
	})

	directories := append([]rolemanifest.BootstrapDirectory{bootstrap.Staging}, bootstrap.Directories...)
	for _, directory := range directories {
		owner := b.manifest.Accounts[directory.Account]
		b.add(rolemanifest.Manager, entry.Entry{
			Command: entry.InstallPath,
			Arguments: []string{
				"-d", "-m", directory.Mode, "-o", owner.Name, "-g", owner.Group, directory.Path,
			},
			Note: fmt.Sprintf("Creates %s, owned by %s, once, when it is absent.", directory.Path, owner.Name),
		})
	}

	for _, placement := range bootstrap.Placements {
		owner := b.manifest.Accounts[placement.Account]
		b.add(rolemanifest.Manager, entry.Entry{
			Command: entry.InstallPath,
			Arguments: []string{
				"-m", placement.Mode, "-o", owner.Name, "-g", owner.Group,
				bootstrap.Staging.Path + "/" + placement.Name, placement.Destination,
			},
			Note: fmt.Sprintf("Places %s, staged by the manager in its own home, at %s for %s.", placement.Name, placement.Destination, owner.Name),
		})
	}

	enrollment := entry.Systemctl("start", bootstrap.Agent.EnrollmentUnit)
	enrollment.Note = fmt.Sprintf("Starts the enrollment unit %s, whose own User=%s carries the identity, so the Agent enrolls from the placed token file.", bootstrap.Agent.EnrollmentUnit, agent.Name)
	b.add(rolemanifest.Manager, enrollment)
	return nil
}

func (b *builder) payloadInstallation() error {
	units, err := b.root(rolemanifest.RootUnits)
	if err != nil {
		return err
	}

	for _, artifact := range b.manifest.Artifacts {
		if artifact.Kind != artifactComponentBundle || !b.familyArtifact(artifact.ID) {
			continue
		}
		bundle, err := b.bundle(artifact.ID)
		if err != nil {
			return err
		}
		base := bundle.PayloadRoot + "/" + bundle.Identity

		for _, role := range b.manifest.ArtifactRoles(artifact.ID) {
			b.add(rolemanifest.Agent, entry.Entry{
				Command: entry.InstallPath,
				Arguments: []string{
					"-m", ConfigurationMode, base + "/etc/*", b.manifest.ConfigurationPath(artifact.ID, role) + "/",
				},
				Note: fmt.Sprintf("Installs the role configuration shipped by the %s bundle into the configuration directory of the %s role.", bundle.Identity, role),
			})
		}
		b.add(rolemanifest.Agent, entry.Entry{
			Command: entry.InstallPath,
			Arguments: []string{
				"-m", ConfigurationMode, base + "/systemd/*", units + "/",
			},
			Note: fmt.Sprintf("Installs the unit files shipped by the %s bundle into %s.", bundle.Identity, units),
		})
	}
	return nil
}

func (b *builder) unitInstallation() error {
	b.add(rolemanifest.Agent, entry.Entry{
		Command:   entry.SystemctlPath,
		Arguments: []string{"daemon-reload"},
		Note:      "Reloads the unit files that have just been installed.",
	})

	for _, pattern := range b.manifest.RoleInstancePatterns() {
		b.add(rolemanifest.Agent, entry.Entry{
			Command:   entry.SystemctlPath,
			Arguments: []string{"enable", pattern.Unit},
			Note:      fmt.Sprintf("Enables every installed %s unit so that it starts with the host.", pattern.Role),
		})
	}

	for _, family := range b.manifest.Families {
		for _, role := range family.Roles {
			if role.Instances.Kind == rolemanifest.InstancesVariable {
				continue
			}
			instances := role.Instances.Values
			if role.Instances.Kind == rolemanifest.InstancesSingleton {
				instances = []string{""}
			}
			for _, instance := range instances {
				unit, err := b.roleUnit(role.Role, instance)
				if err != nil {
					return err
				}
				b.add(rolemanifest.Agent, enableUnit(unit))
			}
		}
	}

	for _, management := range b.manifest.ManagementRoles {
		unit, err := b.roleUnit(management.Role, "")
		if err != nil {
			return err
		}
		b.add(rolemanifest.Manager, enableUnit(unit))
		for _, verb := range controlVerbs {
			control := entry.Systemctl(verb, unit)
			control.Note = fmt.Sprintf("%s %s, a management role unit that only the manager moves.", verbNote(verb), unit)
			b.add(rolemanifest.Manager, control)
		}
	}
	return nil
}

func enableUnit(unit string) entry.Entry {
	return entry.Entry{
		Command:   entry.SystemctlPath,
		Arguments: []string{"enable", unit},
		Note:      fmt.Sprintf("Enables the installed unit %s so that it starts with the host.", unit),
	}
}

func (b *builder) packageInstallation() error {
	for _, wildcard := range b.manifest.Wildcards {
		if wildcard.Position != rolemanifest.PositionOfflineRepositoryInstall {
			continue
		}
		if wildcard.Account != rolemanifest.Manager && wildcard.Account != rolemanifest.Agent {
			return refuse(RuleForbiddenAccount, "the offline repository install is declared for the account %q", wildcard.Account)
		}
		b.addInstallation(entry.Entry{
			Command: entry.DnfPath,
			Arguments: []string{
				"-y", "--disablerepo=*", "--enablerepo=" + b.manifest.OfflineRepository, "install", "*",
			},
			Note: fmt.Sprintf("Installs packages from the signed offline repository %s with every other repository disabled.", b.manifest.OfflineRepository),
		})
	}
	return nil
}

func (b *builder) familyArtifact(id string) bool {
	for _, family := range b.manifest.Families {
		if family.Artifact == id {
			return true
		}
	}
	return false
}

func (b *builder) bundle(artifact string) (Bundle, error) {
	if bundle, resolved := b.bundles[artifact]; resolved {
		return bundle, nil
	}
	bundle, err := b.resolve(artifact)
	if err != nil {
		return Bundle{}, refuse(RuleUnresolvedArtifact, "artifact %s has no resolved bundle: %v", artifact, err)
	}
	b.bundles[artifact] = bundle
	return bundle, nil
}

func (b *builder) familyInstallation(family rolemanifest.Family) error {
	home, err := b.root(rolemanifest.RootHome)
	if err != nil {
		return err
	}
	homePath := home + "/" + family.Account

	b.addInstallation(entry.Entry{
		Command:   entry.GroupaddPath,
		Arguments: []string{"--system", family.Group},
		Note:      fmt.Sprintf("Creates the %s system group when it is absent.", family.Group),
	})

	b.addInstallation(entry.Entry{
		Command: entry.UseraddPath,
		Arguments: []string{
			"--system", "--no-create-home", "--gid", family.Group,
			"--home-dir", homePath, "--shell", entry.NologinShell, family.Account,
		},
		Note: fmt.Sprintf("Creates the %s system account with home %s and no login shell when it is absent.", family.Account, homePath),
	})

	for _, role := range family.Roles {
		path := b.manifest.ConfigurationPath(family.Artifact, role.Role)
		directory := DirectoryEntry(DirectoryPlacementOf(rolemanifest.DirectoryConfiguration, family.Account, family.Group), path)
		directory.Note = fmt.Sprintf("Creates the configuration directory %s of the %s role %s, owned by root so that no role account can rewrite its own configuration.", path, family.Family, role.Role)
		b.addInstallation(directory)
	}

	logPath := b.manifest.LogPath(family.Account)
	logDirectory := DirectoryEntry(DirectoryPlacementOf(rolemanifest.DirectoryLog, family.Account, family.Group), logPath)
	logDirectory.Note = fmt.Sprintf("Creates the local log directory %s of the %s family, owned by %s.", logPath, family.Family, family.Account)
	b.addInstallation(logDirectory)

	if family.HomeRequired {
		home := HomeEntry(family.Account, family.Group, homePath)
		home.Note = fmt.Sprintf("Creates the home directory %s of %s once, when the account is created.", homePath, family.Account)
		b.addInstallation(home)
	}
	return nil
}

func (b *builder) configurationDistribution() error {
	for _, family := range b.manifest.Families {
		for _, role := range family.Roles {
			directory := b.manifest.ConfigurationPath(family.Artifact, role.Role)
			for _, file := range role.ConfigurationFiles {
				if !strings.HasPrefix(file.Path, directory+"/") {
					return refuse(RuleForbiddenDestination, "the configuration file %s of the %s role is outside its declared configuration directory %s", file.Path, role.Role, directory)
				}
				placement := PlacementOf(b.manifest, family.Family, role.Role, file)
				stagingDirectory := placement.DirectoryEntry()
				stagingDirectory.Note = fmt.Sprintf("Creates the staging directory %s, which the %s account owns, so configuration placement writes it as itself rather than as the manager.", placement.Directory, placement.Account)
				b.add(rolemanifest.Agent, stagingDirectory)
				staged := placement.StagingEntry()
				staged.Note = fmt.Sprintf("Writes the rendered %s of the %s role from standard input into the %s account's own staging path, so placing it needs no manager account.", file.Path, role.Role, placement.Account)
				b.add(rolemanifest.Agent, staged)
				installed := placement.InstallEntry()
				installed.Note = fmt.Sprintf("Installs the rendered %s of the %s role from its literal staging path, so one configuration change carries no wildcard.", file.Path, role.Role)
				b.add(rolemanifest.Agent, installed)
			}
		}
	}
	return nil
}

func (b *builder) managementInstallation() error {
	for _, management := range b.manifest.ManagementRoles {
		for _, path := range management.Directories {
			directory := DirectoryEntry(DirectoryPlacementOf(rolemanifest.DirectoryConfiguration, management.Account, management.Group), path)
			directory.Note = fmt.Sprintf("Creates the %s configuration directory %s, owned by root so that only the manager writes into it.", management.Role, path)
			b.add(rolemanifest.Manager, directory)
		}
		logPath := b.manifest.LogPath(management.Account)
		logDirectory := DirectoryEntry(DirectoryPlacementOf(rolemanifest.DirectoryLog, management.Account, management.Group), logPath)
		logDirectory.Note = fmt.Sprintf("Creates the local log directory %s of the %s role, owned by %s.", logPath, management.Role, management.Account)
		b.add(rolemanifest.Manager, logDirectory)
	}
	return nil
}

func (b *builder) agentList() error {
	for _, family := range b.manifest.Families {
		for _, role := range family.Roles {
			if role.Instances.Kind == rolemanifest.InstancesVariable {
				pattern, err := b.variableUnitPattern(role.Role)
				if err != nil {
					return err
				}
				for _, verb := range controlVerbs {
					b.add(rolemanifest.Agent, unitControl(verb, pattern, family.Account))
				}
				continue
			}
			instances := role.Instances.Values
			if role.Instances.Kind == rolemanifest.InstancesSingleton {
				instances = []string{""}
			}
			for _, instance := range instances {
				unit, err := b.roleUnit(role.Role, instance)
				if err != nil {
					return err
				}
				for _, verb := range controlVerbs {
					b.add(rolemanifest.Agent, unitControl(verb, unit, family.Account))
				}
			}
		}
	}
	return nil
}

func (b *builder) agentCommands() error {
	commands, err := DeclaredCommands(b.manifest)
	if err != nil {
		return err
	}
	for _, command := range commands {
		bundle, err := b.bundle(command.Artifact)
		if err != nil {
			return err
		}
		b.add(rolemanifest.Agent, entry.Entry{
			Command:   bundle.PayloadRoot + "/" + bundle.Identity + "/" + command.Executable,
			Arguments: command.Arguments,
			RunAs:     command.RunAs,
			Note:      fmt.Sprintf("%s It runs as the %s account, so the component's own permissions bound it.", command.Reason, command.RunAs),
		})
	}
	return nil
}

func unitControl(verb, unit, account string) entry.Entry {
	control := entry.Systemctl(verb, unit)
	control.Note = fmt.Sprintf("%s %s, which runs as the %s account its own unit declares.", verbNote(verb), unit, account)
	return control
}

func verbNote(verb string) string {
	return strings.ToUpper(verb[:1]) + verb[1:] + "s"
}

func (b *builder) variableUnitPattern(role string) (string, error) {
	pattern, found := b.manifest.RoleInstance(role, rolemanifest.WildcardInstance)
	if !found {
		return "", refuse(RuleForbiddenWildcard, "the variable-count role %s declares no family wildcard", role)
	}
	return pattern.Unit, nil
}

func (b *builder) roleUnit(role, instance string) (string, error) {
	declared, found := b.manifest.RoleInstance(role, instance)
	if !found {
		return "", refuse(RuleForbiddenCommand, "the manifest declares no unit for role %s instance %s", role, instance)
	}
	return declared.Unit, nil
}

func (b *builder) actuatorUnits() error {
	units, err := b.root(rolemanifest.RootUnits)
	if err != nil {
		return err
	}

	for _, action := range b.manifest.NativeActions {
		bundle, err := b.bundle(action.Artifact)
		if err != nil {
			return err
		}
		executable := bundle.PayloadRoot + "/" + bundle.Identity + "/" + action.Executable

		for _, instance := range action.Instances {
			name := action.ActuatorUnitName(instance)
			execStart := strings.Join(append([]string{executable}, action.ArgumentsFor(instance)...), " ")
			b.units = append(b.units, Unit{
				Unit:      name,
				Path:      units + "/" + name,
				Account:   action.Account,
				ExecStart: execStart,
				Content:   renderUnit(action, instance, execStart),
			})
			for _, verb := range actuatorVerbs {
				control := entry.Systemctl(verb, name)
				control.Note = fmt.Sprintf("%s the actuator unit that runs %s on %s as %s. %s", verbNote(verb), action.ID, instance, action.Account, action.EffectNote)
				b.add(rolemanifest.Agent, control)
			}
		}
	}
	return nil
}

func renderUnit(action rolemanifest.NativeAction, instance, execStart string) string {
	lines := []string{
		"[Unit]",
		"Description=OpenDataHub actuator " + action.ID + " on " + instance,
		"",
		"[Service]",
		"Type=oneshot",
		"User=" + action.Account,
		"ExecStart=" + execStart,
	}
	return strings.Join(lines, "\n") + "\n"
}
