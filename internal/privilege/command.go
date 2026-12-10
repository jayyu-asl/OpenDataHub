package privilege

import (
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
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
	if len(argv) == 0 || !literalArgv(argv) {
		return Command{}, false
	}
	text := strings.Join(argv, " ")
	for _, command := range a.commands {
		if command.Entry.Text() == text {
			return command, true
		}
	}
	for _, command := range a.commands {
		if sudoers.Admits([]string{command.Entry.Text()}, text) {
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

func literalArgv(argv []string) bool {
	for _, argument := range argv {
		if !effect.LiteralArgument(argument) {
			return false
		}
	}
	return true
}
