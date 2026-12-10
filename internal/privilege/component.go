package privilege

import (
	"path"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const stopVerb = "stop"

const (
	stopReason     = "Withdraws the instance through the control script its own unit runs, which is how the drain takes it out of service."
	readbackReason = "Reads back what the native action left behind, so the action's evidence is the component's own answer rather than the actuator's exit status."
)

type ComponentCommand struct {
	Artifact   string
	Executable string
	Arguments  []string
	RunAs      string
	Reason     string
}

func (c ComponentCommand) admits(argv []string, payload string) bool {
	if len(argv) != len(c.Arguments)+1 {
		return false
	}
	rest, found := strings.CutPrefix(argv[0], payload+"/")
	if !found {
		return false
	}
	directory, relative, found := strings.Cut(rest, "/")
	if !found || !effect.Literal(directory) || relative != c.Executable {
		return false
	}
	for index, argument := range c.Arguments {
		if argv[index+1] != argument {
			return false
		}
	}
	return true
}

func DeclaredCommands(manifest rolemanifest.Manifest) ([]ComponentCommand, error) {
	commands := []ComponentCommand{}
	for _, family := range manifest.Families {
		for _, role := range family.Roles {
			derived, err := stopCommands(manifest, family, role)
			if err != nil {
				return nil, err
			}
			commands = append(commands, derived...)
		}
	}
	for _, action := range manifest.NativeActions {
		derived, err := readbackCommand(action)
		if err != nil {
			return nil, err
		}
		commands = append(commands, derived...)
	}
	return commands, nil
}

func stopCommands(manifest rolemanifest.Manifest, family rolemanifest.Family, role rolemanifest.Role) ([]ComponentCommand, error) {
	if len(role.Units) == 0 {
		return nil, nil
	}
	if role.Instances.Kind != rolemanifest.InstancesFixed {
		return nil, refuse(RuleForbiddenCommand, "the %s role %s is not fixed-instance, so its declared units carry no one literal stop", family.Family, role.Role)
	}

	commands := make([]ComponentCommand, 0, len(role.Instances.Values))
	for _, instance := range role.Instances.Values {
		unit, found := roleUnitOf(role, instance)
		if !found {
			return nil, refuse(RuleForbiddenCommand, "the %s role %s declares no unit for the instance %s, so the stop names a unit the role manifest does not declare", family.Family, role.Role, instance)
		}
		if unit.User != family.Account {
			return nil, refuse(RuleForbiddenAccount, "the unit %s runs as %s, not as the %s account its family declares", unit.Name, unit.User, family.Account)
		}
		executable, arguments, err := stopArguments(manifest, family, role, unit)
		if err != nil {
			return nil, err
		}
		commands = append(commands, ComponentCommand{
			Artifact:   family.Artifact,
			Executable: executable,
			Arguments:  arguments,
			RunAs:      family.Account,
			Reason:     stopReason,
		})
	}
	return commands, nil
}

func stopArguments(manifest rolemanifest.Manifest, family rolemanifest.Family, role rolemanifest.Role, unit rolemanifest.Unit) (string, []string, error) {
	fields := strings.Fields(unit.ExecStart)
	if len(fields) < 2 {
		return "", nil, refuse(RuleForbiddenCommand, "the unit %s declares no command with a trailing verb", unit.Name)
	}
	executable, found := strings.CutPrefix(fields[0], definition.PayloadPlaceholder+"/")
	if !found || !literalRelativePath(executable) {
		return "", nil, refuse(RuleForbiddenCommand, "the unit %s runs %q, which is not one literal executable inside its artifact's bundle", unit.Name, fields[0])
	}

	arguments := make([]string, 0, len(fields))
	arguments = append(arguments, fields[1:len(fields)-1]...)
	arguments = append(arguments, stopVerb)
	for _, argument := range arguments {
		if !effect.LiteralArgument(argument) {
			return "", nil, refuse(RuleForbiddenArgument, "the unit %s carries the argument %q, which is not one literal token", unit.Name, argument)
		}
		if strings.HasPrefix(argument, "/") && !declaredPath(manifest, family, role.Role, argument) {
			return "", nil, refuse(RuleForbiddenDestination, "the unit %s names %s, which the %s role does not declare", unit.Name, argument, role.Role)
		}
	}
	return executable, arguments, nil
}

func readbackCommand(action rolemanifest.NativeAction) ([]ComponentCommand, error) {
	if action.Readback == nil || len(action.Readback.Arguments) == 0 {
		return nil, nil
	}
	if !literalRelativePath(action.Executable) {
		return nil, refuse(RuleForbiddenCommand, "the native action %s names %q, which is not one literal executable inside its artifact's bundle", action.ID, action.Executable)
	}

	commands := make([]ComponentCommand, 0, len(action.Instances))
	for _, instance := range action.Instances {
		arguments := action.Readback.ArgumentsFor(instance)
		for _, argument := range arguments {
			if !effect.LiteralArgument(argument) {
				return nil, refuse(RuleForbiddenArgument, "the readback of the native action %s carries the argument %q, which is not one literal token", action.ID, argument)
			}
		}
		commands = append(commands, ComponentCommand{
			Artifact:   action.Artifact,
			Executable: action.Executable,
			Arguments:  arguments,
			RunAs:      action.Account,
			Reason:     readbackReason,
		})
	}
	return commands, nil
}

func roleUnitOf(role rolemanifest.Role, instance string) (rolemanifest.Unit, bool) {
	for _, unit := range role.Units {
		name := strings.TrimSuffix(unit.Name, ".service")
		if strings.HasSuffix(name, "-"+instance) || strings.HasSuffix(name, "@"+instance) {
			return unit, true
		}
	}
	return rolemanifest.Unit{}, false
}

func declaredPath(manifest rolemanifest.Manifest, family rolemanifest.Family, role, candidate string) bool {
	if candidate == manifest.ConfigurationPath(family.Artifact, role) || candidate == manifest.LogPath(family.Account) {
		return true
	}
	if family.HomeRequired && candidate == manifest.Roots.Home+"/"+family.Account {
		return true
	}
	for _, declared := range family.Roles {
		if declared.Role != role {
			continue
		}
		for _, file := range declared.ConfigurationFiles {
			if candidate == file.Path || candidate == path.Dir(file.Path) {
				return true
			}
		}
	}
	return false
}

func literalRelativePath(value string) bool {
	if value == "" || strings.Contains(value, "..") {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if !effect.Literal(segment) {
			return false
		}
	}
	return true
}
