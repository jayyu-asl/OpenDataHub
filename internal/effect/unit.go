package effect

import (
	"strings"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
)

const (
	SystemctlPath      = entry.SystemctlPath
	SystemctlUnitTail  = ".service"
	UnitPrefix         = "odh-"
	ActuatorMarker     = "-actuator@"
	ActuatorActionMark = "-actuator-"
	InstanceSeparator  = "@"
	maxTokenLength     = 255
)

func UnitName(family, instance string) string {
	return UnitPrefix + family + "-" + instance + SystemctlUnitTail
}

func ActuatorUnitName(family, instance string) string {
	return UnitPrefix + family + ActuatorMarker + instance + SystemctlUnitTail
}

func RoleUnitName(role, instance string) string {
	return UnitPrefix + role + "-" + instance + SystemctlUnitTail
}

func SingletonUnitName(role string) string {
	return UnitPrefix + role + SystemctlUnitTail
}

func ActuatorActionUnitName(family, action, instance string) string {
	return UnitPrefix + family + ActuatorActionMark + action + InstanceSeparator + instance + SystemctlUnitTail
}

func Literal(token string) bool {
	if token == "" || len(token) > maxTokenLength {
		return false
	}
	for index, char := range token {
		lower := char >= 'a' && char <= 'z'
		upper := char >= 'A' && char <= 'Z'
		digit := char >= '0' && char <= '9'
		if lower || upper || digit {
			continue
		}
		if index > 0 && (char == '-' || char == '_' || char == '.') {
			continue
		}
		return false
	}
	return true
}

func AdmittedUnit(unit string) bool {
	family, instance, found := splitUnit(unit)
	if !found {
		return false
	}
	if !AdmittedFamily(family) || !Literal(instance) {
		return false
	}
	return !strings.Contains(instance, "actuator")
}

func AdmittedActuatorUnit(unit string) bool {
	family, instance, found := splitUnit(unit)
	if !found {
		return false
	}
	if !AdmittedFamily(family) || !strings.HasPrefix(instance, "actuator@") {
		return false
	}
	return Literal(strings.TrimPrefix(instance, "actuator@"))
}

func UnitFamily(unit string) string {
	family, _, found := splitUnit(unit)
	if !found {
		return ""
	}
	return family
}

func SystemctlVerb(kind agentv1.EffectKind) (string, bool) {
	switch kind {
	case KindUnitStart, KindActuatorStart:
		return "start", true
	case KindUnitStop, KindActuatorStop:
		return "stop", true
	case KindUnitRestart:
		return "restart", true
	case KindProbe:
		return "is-active", true
	}
	return "", false
}

func SystemctlPrivilege(verb, unit string) string {
	return entry.Systemctl(verb, unit).Text()
}

func splitUnit(unit string) (string, string, bool) {
	if !strings.HasPrefix(unit, UnitPrefix) || !strings.HasSuffix(unit, SystemctlUnitTail) {
		return "", "", false
	}
	body := strings.TrimSuffix(strings.TrimPrefix(unit, UnitPrefix), SystemctlUnitTail)
	separator := strings.Index(body, "-")
	if separator <= 0 || separator == len(body)-1 {
		return "", "", false
	}
	return body[:separator], body[separator+1:], true
}
