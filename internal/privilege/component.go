package privilege

import (
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const readbackReason = "Reads back what the native action left behind, so the action's evidence is the component's own answer rather than the actuator's exit status."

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
	for _, action := range manifest.NativeActions {
		derived, err := readbackCommand(action)
		if err != nil {
			return nil, err
		}
		commands = append(commands, derived...)
	}
	return commands, nil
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
