package privilege

import (
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

type Control struct {
	Verb     string
	Unit     string
	Declared string
	Account  string
}

func (c Control) Entry() entry.Entry {
	return entry.Systemctl(c.Verb, c.Unit)
}

func (c Control) Text() string {
	return c.Entry().Text()
}

func (c Control) SudoArgv() []string {
	return c.Entry().SudoArgv()
}

type declaredControl struct {
	verb    string
	unit    string
	account string
}

func (d declaredControl) control(unit string) Control {
	return Control{Verb: d.verb, Unit: unit, Declared: d.unit, Account: d.account}
}

type Admission struct {
	Account   string
	payload   string
	units     []declaredControl
	actuators []declaredControl
	commands  []Command
	declared  []ComponentCommand
}

func Admit(manifest rolemanifest.Manifest) Admission {
	payload, _ := manifest.Roots.Get(rolemanifest.RootPayload)
	admission := Admission{
		Account: manifest.Accounts[rolemanifest.Agent].Name,
		payload: payload,
	}
	for _, instance := range manifest.RoleInstances() {
		for _, verb := range controlVerbs {
			admission.units = append(admission.units, declaredFor(manifest, verb, instance.Unit, instance.Authority))
		}
	}
	for _, pattern := range manifest.RoleInstancePatterns() {
		for _, verb := range controlVerbs {
			admission.units = append(admission.units, declaredFor(manifest, verb, pattern.Unit, pattern.Authority))
		}
	}
	for _, action := range manifest.NativeActions {
		authority, declared := roleAuthority(manifest, action.Role)
		if !declared {
			continue
		}
		for _, instance := range action.Instances {
			for _, verb := range actuatorVerbs {
				admission.actuators = append(admission.actuators, declaredFor(manifest, verb, action.ActuatorUnitName(instance), authority))
			}
		}
	}
	commands, err := DeclaredCommands(manifest)
	if err == nil {
		admission.declared = commands
	}
	return admission.withDeclaredCommands().withFamilyInstallation(manifest).withPlacements(manifest)
}

func (a Admission) withFamilyInstallation(manifest rolemanifest.Manifest) Admission {
	installation, err := DeclaredFamilyInstallation(manifest)
	if err != nil {
		return a
	}
	admission := a
	for _, command := range installation {
		admission.commands = append(admission.commands, Command{Entry: command, Account: admission.Account})
	}
	return admission
}

func (a Admission) withPlacements(manifest rolemanifest.Manifest) Admission {
	admission := a
	for _, placement := range DeclaredPlacements(manifest) {
		for _, command := range placement.Commands() {
			admission.commands = append(admission.commands, Command{Entry: command, Account: a.Account})
		}
	}
	return admission
}

func declaredFor(manifest rolemanifest.Manifest, verb, unit, authority string) declaredControl {
	key := rolemanifest.Agent
	if authority == rolemanifest.AuthorityManagement {
		key = rolemanifest.Manager
	}
	return declaredControl{
		verb:    verb,
		unit:    unit,
		account: manifest.Accounts[key].Name,
	}
}

func roleAuthority(manifest rolemanifest.Manifest, role string) (string, bool) {
	for _, family := range manifest.Families {
		for _, declared := range family.Roles {
			if declared.Role == role {
				return declared.Authority, true
			}
		}
	}
	return "", false
}

func (a Admission) Controls() []Control {
	controls := make([]Control, 0, len(a.units)+len(a.actuators))
	for _, item := range a.units {
		controls = append(controls, item.control(item.unit))
	}
	for _, item := range a.actuators {
		controls = append(controls, item.control(item.unit))
	}
	return controls
}

func (a Admission) UnitControl(verb, unit string) (Control, bool) {
	return lookup(a.units, verb, unit)
}

func (a Admission) ActuatorControl(verb, unit string) (Control, bool) {
	return lookup(a.actuators, verb, unit)
}

func (a Admission) Declares(unit string) bool {
	if !literalUnit(unit) {
		return false
	}
	for _, item := range a.units {
		if item.unit == unit || matchesWildcard(item.unit, unit) {
			return true
		}
	}
	for _, item := range a.actuators {
		if item.unit == unit {
			return true
		}
	}
	return false
}

func lookup(declared []declaredControl, verb, unit string) (Control, bool) {
	if !literalUnit(unit) {
		return Control{}, false
	}
	for _, item := range declared {
		if item.verb == verb && item.unit == unit {
			return item.control(unit), true
		}
	}
	for _, item := range declared {
		if item.verb == verb && matchesWildcard(item.unit, unit) {
			return item.control(unit), true
		}
	}
	return Control{}, false
}

func literalUnit(unit string) bool {
	prefix, instance, found := strings.Cut(unit, "@")
	if !found {
		return effect.Literal(unit)
	}
	return effect.Literal(prefix) && effect.Literal(instance)
}

func matchesWildcard(pattern, unit string) bool {
	star := strings.Index(pattern, "*")
	if star < 0 || strings.Contains(pattern[star+1:], "*") {
		return false
	}
	prefix, suffix := pattern[:star], pattern[star+1:]
	if !strings.HasPrefix(unit, prefix) || !strings.HasSuffix(unit, suffix) {
		return false
	}
	return len(unit) > len(prefix)+len(suffix)
}
