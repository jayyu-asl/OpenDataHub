package privilege

import (
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
)

const (
	maxArguments = 64
	maxArgument  = 1024
)

type Command struct {
	Entry   entry.Entry
	Account string
}

func (a Admission) Commands() []Command {
	return append([]Command{}, a.commands...)
}

func (a Admission) WithCommands(commands []Command) Admission {
	merged := a
	merged.commands = append(append([]Command{}, a.commands...), commands...)
	return merged
}

func (a Admission) Command(argv []string) (Command, bool) {
	if !structuralArgv(argv) {
		return Command{}, false
	}
	for _, command := range a.commands {
		if literalControl(command.Entry.Argv(), argv) {
			return command, true
		}
	}
	text := strings.Join(argv, " ")
	for _, command := range a.commands {
		if sudoers.Admits([]string{command.Entry.Text()}, text) && pinned(argv, command.Entry) {
			return command, true
		}
	}
	for _, declared := range a.declared {
		if !declared.admits(argv, a.payload) {
			continue
		}
		return Command{
			Entry:   entry.Entry{Command: argv[0], Arguments: argv[1:], RunAs: declared.RunAs},
			Account: a.Account,
		}, true
	}
	return Command{}, false
}

func (a Admission) withDeclaredCommands() Admission {
	admission := a
	for _, control := range append(append([]declaredControl{}, a.units...), a.actuators...) {
		admission.commands = append(admission.commands, Command{
			Entry:   entry.Systemctl(control.verb, control.unit),
			Account: control.account,
		})
	}
	return admission
}

func literalControl(declared, argv []string) bool {
	if len(declared) != len(argv) {
		return false
	}
	for index := range declared {
		if declared[index] != argv[index] {
			return false
		}
	}
	return !strings.ContainsAny(strings.Join(argv, " "), "*?[")
}

func pinned(argv []string, subject entry.Entry) bool {
	for _, argument := range argv {
		if concrete(argument) {
			continue
		}
		if !strings.HasPrefix(argument, "-") || !carries(subject, argument) {
			return false
		}
	}
	return true
}

func concrete(argument string) bool {
	if effect.LiteralArgument(argument) {
		return true
	}
	if strings.HasSuffix(argument, "/") {
		return effect.LiteralAbsolutePath(strings.TrimSuffix(argument, "/"))
	}
	return false
}

func carries(subject entry.Entry, argument string) bool {
	for _, declared := range subject.Arguments {
		if declared == argument {
			return true
		}
	}
	return false
}

func MatchText(pattern, text string) bool { return sudoers.Admits([]string{pattern}, text) }

func structuralArgv(argv []string) bool {
	if len(argv) == 0 || len(argv) > maxArguments {
		return false
	}
	for _, argument := range argv {
		if argument == "" || len(argument) > maxArgument || strings.ContainsRune(argument, 0) {
			return false
		}
	}
	return true
}
