package privilege

import (
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

var admittedCommands = map[string]bool{
	entry.SystemctlPath: true,
	entry.InstallPath:   true,
	entry.GroupaddPath:  true,
	entry.UseraddPath:   true,
	entry.DnfPath:       true,
	entry.TeePath:       true,
}

func (b *builder) audit() error {
	if err := b.auditManifest(); err != nil {
		return err
	}
	for _, key := range []string{rolemanifest.Manager, rolemanifest.Agent} {
		for _, item := range b.lists[key] {
			if err := b.auditEntry(key, item); err != nil {
				return err
			}
		}
	}
	for _, unit := range b.units {
		if err := b.auditUnit(unit); err != nil {
			return err
		}
	}
	return nil
}

func (b *builder) auditManifest() error {
	for _, name := range []string{rolemanifest.RootPayload, rolemanifest.RootUnits, rolemanifest.RootHome} {
		root, err := b.root(name)
		if err != nil {
			return err
		}
		if !effect.LiteralAbsolutePath(root) {
			return refuse(RuleForbiddenDestination, "the %s root is not a literal absolute path: %s", name, root)
		}
	}
	for _, directory := range append(b.manifest.ConfigurationDirectories(), b.manifest.LogDirectories()...) {
		if !effect.LiteralAbsolutePath(directory) {
			return refuse(RuleForbiddenDestination, "the declared directory %s is not a literal absolute path", directory)
		}
	}

	if !effect.Literal(b.manifest.OfflineRepository) {
		return refuse(RuleForbiddenArgument, "the offline repository is not a literal token: %s", b.manifest.OfflineRepository)
	}

	first, second := b.account(rolemanifest.Manager), b.account(rolemanifest.Agent)
	if !effect.Literal(first) || !effect.Literal(second) || first == second {
		return refuse(RuleForbiddenAccount, "the manager and the agent must be distinct literal accounts: %s, %s", first, second)
	}

	hostAccounts := map[string]bool{first: true, second: true}
	for _, family := range b.manifest.Families {
		if hostAccounts[family.Account] {
			return refuse(RuleForbiddenAccount, "the family account %s is one of the two host accounts", family.Account)
		}
		for _, role := range family.Roles {
			if role.Authority != rolemanifest.AuthorityDataPlane && role.Authority != rolemanifest.AuthorityFoundation {
				return refuse(RuleForbiddenAuthority, "the role %s of family %s carries the authority %q, which never reaches the agent's list", role.Role, family.Family, role.Authority)
			}
		}
	}
	for _, management := range b.manifest.ManagementRoles {
		if management.Authority != rolemanifest.AuthorityManagement {
			return refuse(RuleForbiddenAuthority, "the management role %s carries the authority %q", management.Role, management.Authority)
		}
		if err := b.auditManagementUnit(management); err != nil {
			return err
		}
	}
	for _, action := range b.manifest.NativeActions {
		if hostAccounts[action.Account] {
			return refuse(RuleForbiddenAccount, "the native action %s would run as the host account %s", action.ID, action.Account)
		}
	}

	payload, err := b.root(rolemanifest.RootPayload)
	if err != nil {
		return err
	}
	for artifact, bundle := range b.bundles {
		if !b.shape && !effect.Literal(bundle.Identity) {
			return refuse(RuleForbiddenBundle, "the resolved identity of artifact %s is not a literal token: %s", artifact, bundle.Identity)
		}
		if !effect.LiteralAbsolutePath(bundle.PayloadRoot) {
			return refuse(RuleForbiddenBundle, "the resolved payload root of artifact %s is not a literal absolute path: %s", artifact, bundle.PayloadRoot)
		}
		if bundle.PayloadRoot != payload {
			return refuse(RuleForbiddenBundle, "the resolved payload root of artifact %s is %s, not the payload root the manifest declares (%s)", artifact, bundle.PayloadRoot, payload)
		}
	}
	return nil
}

func (b *builder) auditManagementUnit(management rolemanifest.ManagementRole) error {
	for _, family := range b.manifest.Families {
		for _, role := range family.Roles {
			if role.Role != management.Role {
				continue
			}
			return refuse(RuleForbiddenUnit, "the management role %s names the role the %s family declares, so its singleton unit %s is not a unit the manifest declares for the management plane", management.Role, family.Family, effect.SingletonUnitName(management.Role))
		}
	}
	return nil
}

func (b *builder) auditEntry(key string, item Entry) error {
	if item.Command.RunAs != "" {
		return b.auditComponentEntry(key, item)
	}
	if !admittedCommands[item.Command.Command] {
		return refuse(RuleForbiddenCommand, "the entry names an executable outside the admitted installation and unit-control set: %s", item.Command.Command)
	}
	if item.Note() == "" || strings.ContainsAny(item.Note(), "\n\r") {
		return refuse(RuleMissingEffectNote, "the entry %q carries no one-line effect note", item.Text())
	}
	if len(item.Command.Arguments) == 0 {
		return refuse(RuleForbiddenArgument, "the entry %q carries no argument", item.Text())
	}
	for _, argument := range item.Command.Arguments {
		if err := b.auditArgument(key, item, argument); err != nil {
			return err
		}
	}
	switch item.Command.Command {
	case entry.SystemctlPath:
		return b.auditUnitEntry(key, item)
	case entry.InstallPath:
		return b.auditInstallation(item)
	case entry.TeePath:
		return b.auditStaging(item)
	case entry.GroupaddPath, entry.UseraddPath:
		return b.auditAccountCreation(item)
	}
	return nil
}

func (b *builder) auditComponentEntry(key string, item Entry) error {
	if key != rolemanifest.Agent {
		return refuse(RuleForbiddenAccount, "the %s's list carries the component command %q, which only the agent runs", key, item.Text())
	}
	if !b.componentAccount(item.Command.RunAs) {
		return refuse(RuleForbiddenAccount, "the entry %q runs as %s, which is no account the role manifest declares", item.Text(), item.Command.RunAs)
	}
	if !b.declaredBundleExecutable(item.Command.Command) {
		return refuse(RuleForbiddenCommand, "the entry %q runs %q, which is not an executable inside a resolved bundle", item.Text(), item.Command.Command)
	}
	if item.Note() == "" || strings.ContainsAny(item.Note(), "\n\r") {
		return refuse(RuleMissingEffectNote, "the entry %q carries no one-line effect note", item.Text())
	}
	if len(item.Command.Arguments) == 0 {
		return refuse(RuleForbiddenArgument, "the entry %q carries no argument", item.Text())
	}
	for _, argument := range item.Command.Arguments {
		if !effect.LiteralArgument(argument) {
			return refuse(RuleForbiddenArgument, "the entry %q carries the argument %q, which is not one literal token", item.Text(), argument)
		}
	}
	return nil
}

func (b *builder) componentAccount(account string) bool {
	for _, family := range b.manifest.Families {
		if family.Account == account {
			return true
		}
	}
	return false
}

func (b *builder) auditUnitEntry(key string, item Entry) error {
	arguments := item.Command.Arguments
	if arguments[0] == "daemon-reload" {
		return nil
	}
	unit := arguments[len(arguments)-1]
	if !strings.ContainsAny(unit, "*?[]") && !b.declaredUnit(unit) {
		return refuse(RuleForbiddenUnit, "the entry %q names the unit %s, which the role manifest does not declare", item.Text(), unit)
	}
	if key == rolemanifest.Agent && b.managementUnit(unit) {
		return refuse(RuleForbiddenAuthority, "the agent's list carries the unit of a management role: %q", item.Text())
	}
	return nil
}

func (b *builder) declaredUnit(unit string) bool {
	if unit == b.manifest.Bootstrap.Agent.EnrollmentUnit {
		return true
	}
	admission := Admission{units: unitControls(b.manifest), actuators: actuatorControls(b.manifest)}
	return admission.Declares(unit)
}

func (b *builder) auditInstallation(item Entry) error {
	plan := installPlanOf(item.Command.Arguments)
	if plan.owner != "" && !b.declaredAccount(plan.owner) {
		return refuse(RuleForbiddenAccount, "the entry %q names the account %s, which the role manifest does not declare", item.Text(), plan.owner)
	}
	if plan.group != "" && !b.declaredGroup(plan.group) {
		return refuse(RuleForbiddenAccount, "the entry %q names the group %s, which the role manifest does not declare", item.Text(), plan.group)
	}
	if !literalMode(plan.mode) {
		return refuse(RuleForbiddenArgument, "the entry %q names the mode %q, which is not one literal mode", item.Text(), plan.mode)
	}
	if len(plan.operands) == 0 {
		return refuse(RuleForbiddenArgument, "the entry %q names no path", item.Text())
	}

	directories, files, sources := b.declaredPaths()
	destination := plan.operands[len(plan.operands)-1]
	if plan.directory {
		if !directories[trimSlash(destination)] {
			return refuse(RuleForbiddenDestination, "the entry %q creates %s, which the role manifest does not declare", item.Text(), destination)
		}
		return nil
	}
	if !directories[trimSlash(destination)] && !files[destination] {
		return refuse(RuleForbiddenDestination, "the entry %q installs into %s, which the role manifest does not declare", item.Text(), destination)
	}
	for _, source := range plan.operands[:len(plan.operands)-1] {
		if sources[source] || b.declaredBundleSubtree(source) {
			continue
		}
		return refuse(RuleForbiddenDestination, "the entry %q installs from %s, which is not a declared staging path or bundle subtree", item.Text(), source)
	}
	return nil
}

func (b *builder) auditStaging(item Entry) error {
	if len(item.Command.Arguments) != 1 {
		return refuse(RuleForbiddenArgument, "the entry %q writes a staging file and names nothing else", item.Text())
	}
	_, _, sources := b.declaredPaths()
	if !sources[item.Command.Arguments[0]] {
		return refuse(RuleForbiddenDestination, "the entry %q writes %s, which is no declared staging path", item.Text(), item.Command.Arguments[0])
	}
	return nil
}

func (b *builder) auditAccountCreation(item Entry) error {
	if item.Command.Command == entry.GroupaddPath {
		group := item.Command.Arguments[len(item.Command.Arguments)-1]
		if !b.declaredGroup(group) {
			return refuse(RuleForbiddenAccount, "the entry %q creates the group %s, which the role manifest does not declare", item.Text(), group)
		}
		return nil
	}

	account := item.Command.Arguments[len(item.Command.Arguments)-1]
	if !b.declaredAccount(account) {
		return refuse(RuleForbiddenAccount, "the entry %q creates the account %s, which the role manifest does not declare", item.Text(), account)
	}
	for index, argument := range item.Command.Arguments {
		if argument != "--gid" || index+1 >= len(item.Command.Arguments) {
			continue
		}
		if !b.declaredGroup(item.Command.Arguments[index+1]) {
			return refuse(RuleForbiddenAccount, "the entry %q names the group %s, which the role manifest does not declare", item.Text(), item.Command.Arguments[index+1])
		}
	}
	return nil
}

func (b *builder) declaredAccount(name string) bool {
	if name == ConfigurationOwner {
		return true
	}
	for _, key := range []string{rolemanifest.Manager, rolemanifest.Agent} {
		if b.account(key) == name {
			return true
		}
	}
	if b.componentAccount(name) {
		return true
	}
	for _, management := range b.manifest.ManagementRoles {
		if management.Account == name {
			return true
		}
	}
	for _, action := range b.manifest.NativeActions {
		if action.Account == name {
			return true
		}
	}
	return false
}

func (b *builder) declaredGroup(name string) bool {
	if name == ConfigurationGroup {
		return true
	}
	for _, key := range []string{rolemanifest.Manager, rolemanifest.Agent} {
		if b.manifest.Accounts[key].Group == name {
			return true
		}
	}
	for _, family := range b.manifest.Families {
		if family.Group == name {
			return true
		}
	}
	for _, management := range b.manifest.ManagementRoles {
		if management.Group == name {
			return true
		}
	}
	return false
}

func (b *builder) declaredPaths() (map[string]bool, map[string]bool, map[string]bool) {
	directories := map[string]bool{}
	files := map[string]bool{}
	sources := map[string]bool{}

	for _, directory := range append(b.manifest.ConfigurationDirectories(), b.manifest.LogDirectories()...) {
		directories[directory] = true
	}
	directories[b.manifest.Bootstrap.Staging.Path] = true
	for _, directory := range b.manifest.Bootstrap.Directories {
		directories[directory.Path] = true
	}
	if units, err := b.root(rolemanifest.RootUnits); err == nil {
		directories[units] = true
	}
	if home, err := b.root(rolemanifest.RootHome); err == nil {
		for _, family := range b.manifest.Families {
			if family.HomeRequired {
				directories[home+"/"+family.Account] = true
			}
		}
	}
	for _, family := range b.manifest.Families {
		for _, role := range family.Roles {
			for _, file := range role.ConfigurationFiles {
				directories[b.manifest.ConfigurationStagedDirectory(family.Family, role.Role, file.Path)] = true
			}
		}
	}
	for _, placement := range b.manifest.Bootstrap.Placements {
		files[placement.Destination] = true
		sources[b.manifest.Bootstrap.Staging.Path+"/"+placement.Name] = true
	}
	for _, family := range b.manifest.Families {
		for _, role := range family.Roles {
			for _, file := range role.ConfigurationFiles {
				files[file.Path] = true
				sources[b.manifest.ConfigurationStagingPath(family.Family, role.Role, file.Path)] = true
			}
		}
	}
	return directories, files, sources
}

type installationPlan struct {
	directory bool
	mode      string
	owner     string
	group     string
	operands  []string
}

func installPlanOf(arguments []string) installationPlan {
	plan := installationPlan{operands: make([]string, 0, len(arguments))}
	for index := 0; index < len(arguments); index++ {
		switch arguments[index] {
		case "-d":
			plan.directory = true
		case "-m":
			if index+1 < len(arguments) {
				plan.mode = arguments[index+1]
				index++
			}
		case "-o":
			if index+1 < len(arguments) {
				plan.owner = arguments[index+1]
				index++
			}
		case "-g":
			if index+1 < len(arguments) {
				plan.group = arguments[index+1]
				index++
			}
		default:
			plan.operands = append(plan.operands, arguments[index])
		}
	}
	return plan
}

func literalMode(mode string) bool {
	if len(mode) < 3 || len(mode) > 4 {
		return false
	}
	for index := 0; index < len(mode); index++ {
		if mode[index] < '0' || mode[index] > '7' {
			return false
		}
	}
	return true
}

func trimSlash(path string) string {
	return strings.TrimSuffix(path, "/")
}

func (b *builder) auditArgument(key string, item Entry, argument string) error {
	if argument == "" {
		return refuse(RuleForbiddenArgument, "the entry %q carries an empty argument", item.Text())
	}
	if effect.ForbiddenToken(argument) {
		return refuse(RuleForbiddenArgument, "the entry %q carries the forbidden token %q", item.Text(), argument)
	}
	if strings.ContainsAny(argument, effect.ForbiddenCharacters) {
		return refuse(RuleForbiddenArgument, "the argument %q of %q carries a separator or shell character", argument, item.Text())
	}
	if strings.Contains(argument, "..") {
		return refuse(RuleForbiddenArgument, "the argument %q of %q traverses a path", argument, item.Text())
	}
	if !strings.ContainsAny(argument, "*?[]") {
		return nil
	}
	return b.auditWildcard(key, item, argument)
}

func (b *builder) auditWildcard(key string, item Entry, argument string) error {
	switch item.Command.Command {
	case entry.SystemctlPath:
		if item.Command.Arguments[0] == "enable" && b.declaredUnitPattern(argument) {
			return nil
		}
		if key == rolemanifest.Agent && contains(controlVerbs, item.Command.Arguments[0]) && b.declaredUnitPattern(argument) {
			return nil
		}
	case entry.InstallPath:
		if b.declaredBundleSubtree(argument) {
			return nil
		}
	case entry.DnfPath:
		if b.declares(rolemanifest.PositionOfflineRepositoryInstall) && (argument == "--disablerepo=*" || argument == "*") {
			return nil
		}
	}
	return refuse(RuleForbiddenWildcard, "the argument %q of %q is a wildcard the role manifest does not declare", argument, item.Text())
}

func (b *builder) declares(position string) bool {
	for _, wildcard := range b.manifest.Wildcards {
		if wildcard.Position == position {
			return true
		}
	}
	return false
}

func (b *builder) declaresRole(position, role string) bool {
	for _, wildcard := range b.manifest.Wildcards {
		if wildcard.Position == position && wildcard.Role == role {
			return true
		}
	}
	return false
}

func (b *builder) declaredUnitPattern(argument string) bool {
	for _, pattern := range b.manifest.RoleInstancePatterns() {
		if !effect.Literal(pattern.Role) {
			continue
		}
		if argument == pattern.Unit && strings.Count(argument, "*") == 1 && b.declaresRole(rolemanifest.PositionVariableCountRoleUnit, pattern.Role) {
			return true
		}
	}
	return false
}

func (b *builder) declaredBundleSubtree(argument string) bool {
	if !strings.HasSuffix(argument, "/*") || !b.declares(rolemanifest.PositionBundleSubtreeInstall) {
		return false
	}
	prefix := strings.TrimSuffix(argument, "/*")
	for _, bundle := range b.bundles {
		base := bundle.PayloadRoot + "/" + bundle.Identity
		if !strings.HasPrefix(prefix, base+"/") {
			continue
		}
		subtree := strings.TrimPrefix(prefix, base+"/")
		if effect.Literal(subtree) {
			return true
		}
	}
	return false
}

func (b *builder) managementUnit(unit string) bool {
	for _, management := range b.manifest.ManagementRoles {
		declared, found := b.manifest.RoleInstance(management.Role, "")
		if found && declared.Unit == unit {
			return true
		}
	}
	return false
}

func (b *builder) auditUnit(unit Unit) error {
	fields := strings.Split(unit.ExecStart, " ")
	if !b.declaredBundleExecutable(fields[0]) {
		return refuse(RuleForbiddenCommand, "the actuator unit %s runs %q, which is not an executable inside a resolved bundle", unit.Unit, fields[0])
	}
	for _, argument := range fields[1:] {
		if argument == "" || effect.ForbiddenToken(argument) {
			return refuse(RuleForbiddenArgument, "the actuator unit %s carries the forbidden argument %q", unit.Unit, argument)
		}
		if strings.ContainsAny(argument, effect.ForbiddenCharacters) || strings.ContainsAny(argument, "*?[]") {
			return refuse(RuleForbiddenArgument, "the actuator unit %s carries the argument %q, which is not one literal token", unit.Unit, argument)
		}
		if strings.Contains(argument, "/") && !effect.LiteralPathArgument(argument) {
			return refuse(RuleForbiddenArgument, "the actuator unit %s carries the argument %q, which is neither one literal token nor one literal absolute path", unit.Unit, argument)
		}
	}
	for _, line := range strings.Split(unit.Content, "\n") {
		if strings.HasPrefix(line, "[") {
			continue
		}
		if strings.ContainsAny(line, "*?[]") {
			return refuse(RuleForbiddenWildcard, "the actuator unit %s carries a wildcard: %s", unit.Unit, line)
		}
	}
	return nil
}

func (b *builder) declaredBundleExecutable(command string) bool {
	for _, bundle := range b.bundles {
		base := bundle.PayloadRoot + "/" + bundle.Identity + "/"
		if !strings.HasPrefix(command, base) {
			continue
		}
		relative := strings.TrimPrefix(command, base)
		admitted := relative != ""
		for _, segment := range strings.Split(relative, "/") {
			if !effect.Literal(segment) {
				admitted = false
				break
			}
		}
		if admitted {
			return true
		}
	}
	return false
}

func contains(values []string, candidate string) bool {
	for _, value := range values {
		if value == candidate {
			return true
		}
	}
	return false
}
