package privilege

import (
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const forbiddenCharacters = ";|&$`<>()\\'\" \t\n\r"

var admittedCommands = map[string]bool{
	entry.SystemctlPath: true,
	entry.InstallPath:   true,
	entry.GroupaddPath:  true,
	entry.UseraddPath:   true,
	entry.Sha256sumPath: true,
	entry.DnfPath:       true,
}

var forbiddenArguments = map[string]bool{
	"ALL":      true,
	"all":      true,
	"sh":       true,
	"bash":     true,
	"zsh":      true,
	"ksh":      true,
	"dash":     true,
	"csh":      true,
	"fish":     true,
	"env":      true,
	"python":   true,
	"python3":  true,
	"perl":     true,
	"ruby":     true,
	"node":     true,
	"awk":      true,
	"find":     true,
	"-exec":    true,
	"-c":       true,
	"sudo":     true,
	"su":       true,
	"kinit":    true,
	"keytab":   true,
	"visudo":   true,
	"sudoedit": true,
}

func (b *builder) audit() error {
	if err := b.auditManifest(); err != nil {
		return err
	}
	for _, principal := range []string{PrincipalA, PrincipalB} {
		for _, item := range b.lists[principal] {
			if err := b.auditEntry(item); err != nil {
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
	for _, name := range []string{"payload", "config", "state", "log", "units", "home"} {
		root, err := b.root(name)
		if err != nil {
			return err
		}
		if !literalAbsolutePath(root) {
			return refuse(RuleForbiddenDestination, "the %s root is not a literal absolute path: %s", name, root)
		}
	}

	if !effect.Literal(b.manifest.OfflineRepository) {
		return refuse(RuleForbiddenArgument, "the offline repository is not a literal token: %s", b.manifest.OfflineRepository)
	}

	first, second := b.account(PrincipalA), b.account(PrincipalB)
	if !effect.Literal(first) || !effect.Literal(second) || first == second {
		return refuse(RuleForbiddenPrincipal, "the two principals must be distinct literal accounts: %s, %s", first, second)
	}

	principals := map[string]bool{first: true, second: true}
	for _, family := range b.manifest.Families {
		if principals[family.Account] {
			return refuse(RuleForbiddenPrincipal, "the family account %s is one of the two privileged principals", family.Account)
		}
		for _, role := range family.Roles {
			if role.Authority != rolemanifest.AuthorityDataPlane && role.Authority != rolemanifest.AuthorityFoundation {
				return refuse(RuleForbiddenAuthority, "the role %s of family %s carries the authority %q, which never reaches List B", role.Role, family.Family, role.Authority)
			}
		}
	}
	for _, management := range b.manifest.ManagementRoles {
		if management.Authority != rolemanifest.AuthorityManagement {
			return refuse(RuleForbiddenAuthority, "the management role %s carries the authority %q", management.Role, management.Authority)
		}
	}
	for _, action := range b.manifest.NativeActions {
		if principals[action.Account] {
			return refuse(RuleForbiddenPrincipal, "the native action %s would run as the privileged principal %s", action.ID, action.Account)
		}
	}

	payload, err := b.root("payload")
	if err != nil {
		return err
	}
	for artifact, bundle := range b.bundles {
		if !effect.Literal(bundle.Identity) {
			return refuse(RuleForbiddenBundle, "the resolved identity of artifact %s is not a literal token: %s", artifact, bundle.Identity)
		}
		if !literalAbsolutePath(bundle.PayloadRoot) {
			return refuse(RuleForbiddenBundle, "the resolved payload root of artifact %s is not a literal absolute path: %s", artifact, bundle.PayloadRoot)
		}
		if bundle.PayloadRoot != payload {
			return refuse(RuleForbiddenBundle, "the resolved payload root of artifact %s is %s, not the payload root the manifest declares (%s)", artifact, bundle.PayloadRoot, payload)
		}
	}
	return nil
}

func (b *builder) auditEntry(item Entry) error {
	if !admittedCommands[item.Command.Command] {
		return refuse(RuleForbiddenCommand, "the entry names an executable outside the admitted installation and unit-control set: %s", item.Command.Command)
	}
	if item.Account != b.account(item.Principal) {
		return refuse(RuleForbiddenPrincipal, "the entry %q is granted to %s, not to principal %s", item.Text(), item.Account, item.Principal)
	}
	if item.Note() == "" || strings.ContainsAny(item.Note(), "\n\r") {
		return refuse(RuleMissingEffectNote, "the entry %q carries no one-line effect note", item.Text())
	}
	if len(item.Command.Arguments) == 0 {
		return refuse(RuleForbiddenArgument, "the entry %q carries no argument", item.Text())
	}
	if item.Command.Command == entry.DnfPath && item.Principal != PrincipalA {
		return refuse(RuleForbiddenPrincipal, "the offline repository install is granted to principal %s", item.Principal)
	}
	if item.Principal == PrincipalB {
		if item.Command.Command != entry.SystemctlPath {
			return refuse(RuleForbiddenCommand, "List B carries an installation command: %q", item.Text())
		}
		if !contains(controlVerbs, item.Command.Arguments[0]) {
			return refuse(RuleForbiddenCommand, "List B carries the verb %q: %q", item.Command.Arguments[0], item.Text())
		}
		if b.managementUnit(item.Command.Arguments[len(item.Command.Arguments)-1]) {
			return refuse(RuleForbiddenAuthority, "List B carries the unit of a management role: %q", item.Text())
		}
	}
	for _, argument := range item.Command.Arguments {
		if err := b.auditArgument(item, argument); err != nil {
			return err
		}
	}
	return nil
}

func (b *builder) auditArgument(item Entry, argument string) error {
	if argument == "" {
		return refuse(RuleForbiddenArgument, "the entry %q carries an empty argument", item.Text())
	}
	if forbiddenArguments[argument] {
		return refuse(RuleForbiddenArgument, "the entry %q carries the forbidden token %q", item.Text(), argument)
	}
	if strings.ContainsAny(argument, forbiddenCharacters) {
		return refuse(RuleForbiddenArgument, "the argument %q of %q carries a separator or shell character", argument, item.Text())
	}
	if strings.Contains(argument, "..") {
		return refuse(RuleForbiddenArgument, "the argument %q of %q traverses a path", argument, item.Text())
	}
	if !strings.ContainsAny(argument, "*?[]") {
		return nil
	}
	return b.auditWildcard(item, argument)
}

func (b *builder) auditWildcard(item Entry, argument string) error {
	switch item.Command.Command {
	case entry.SystemctlPath:
		if item.Command.Arguments[0] == "enable" && item.Principal == PrincipalA && b.declaredUnitPattern(argument) {
			return nil
		}
		if item.Principal == PrincipalB && contains(controlVerbs, item.Command.Arguments[0]) && b.declaredUnitPattern(argument) {
			return nil
		}
	case entry.InstallPath:
		if b.declaredBundleSubtree(argument) || b.declaredDestinationLeaf(argument) {
			return nil
		}
	case entry.DnfPath:
		if item.Principal == PrincipalA && b.declares(rolemanifest.PositionOfflineRepositoryInstall) && (argument == "--disablerepo=*" || argument == "*") {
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

func (b *builder) declaresRoot(position, root string) bool {
	for _, wildcard := range b.manifest.Wildcards {
		if wildcard.Position == position && wildcard.Root == root {
			return true
		}
	}
	return false
}

func (b *builder) declaredUnitPattern(argument string) bool {
	for _, variable := range b.manifest.VariableCountRoles() {
		if !effect.Literal(variable.Role) {
			continue
		}
		if argument == variable.UnitPattern && strings.Count(argument, "*") == 1 && b.declaresRole(rolemanifest.PositionVariableCountRoleUnit, variable.Role) {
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

func (b *builder) declaredDestinationLeaf(argument string) bool {
	for _, name := range []string{"config", "state", "log"} {
		root, declared := b.manifest.Roots.Get(name)
		if !declared {
			continue
		}
		if argument == root+"/*" && b.declaresRoot(rolemanifest.PositionRoleDirectoryCreation, name) {
			return true
		}
		if argument == root+"/*/conf/" && b.declares(rolemanifest.PositionRoleConfigurationDestination) {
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
		if argument == "" || forbiddenArguments[argument] {
			return refuse(RuleForbiddenArgument, "the actuator unit %s carries the forbidden argument %q", unit.Unit, argument)
		}
		if strings.ContainsAny(argument, forbiddenCharacters) || strings.ContainsAny(argument, "*?[]/") {
			return refuse(RuleForbiddenArgument, "the actuator unit %s carries the argument %q, which is not one literal token", unit.Unit, argument)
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

func literalAbsolutePath(path string) bool {
	if !strings.HasPrefix(path, "/") || path == "/" {
		return false
	}
	if strings.Contains(path, "..") {
		return false
	}
	for _, segment := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if !effect.Literal(segment) {
			return false
		}
	}
	return true
}

func contains(values []string, candidate string) bool {
	for _, value := range values {
		if value == candidate {
			return true
		}
	}
	return false
}
