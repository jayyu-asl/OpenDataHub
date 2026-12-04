package privilege

import (
	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

type Derivation struct {
	manifest  rolemanifest.Manifest
	admission Admission
}

func NewDerivation(manifest rolemanifest.Manifest) Derivation {
	return Derivation{manifest: manifest, admission: Admit(manifest)}
}

func (d Derivation) Effect(probe, desiredState, service, instance string, probeOnly bool) (effect.TypedEffect, bool) {
	kind, known := effect.Kind(probe, desiredState)
	if !known {
		return effect.TypedEffect{}, false
	}
	if kind == effect.KindPatroniCall {
		return effect.TypedEffect{Kind: kind, Target: effect.PatroniTarget}, true
	}
	if kind == effect.KindPrivilegeList {
		return effect.TypedEffect{Kind: kind}, true
	}
	if probeOnly {
		kind = effect.KindProbe
	}

	unit, declared := d.unit(probe, service, instance)
	if !declared || !d.admits(kind, unit) {
		return effect.TypedEffect{}, false
	}
	return effect.TypedEffect{Kind: kind, Unit: unit}, true
}

func (d Derivation) unit(probe, service, instance string) (string, bool) {
	if probe == effect.ProbeActuatorResult {
		action, declared := d.manifest.NativeAction(service)
		if !declared {
			return "", false
		}
		return action.ActuatorUnitName(instance), true
	}
	if declared, found := d.manifest.RoleInstance(service, instance); found {
		return declared.Unit, true
	}
	if instance == "" {
		return "", false
	}
	for _, variable := range d.manifest.VariableCountRoles() {
		if variable.Role == service {
			return effect.RoleUnitName(variable.Role, instance), true
		}
	}
	return "", false
}

func (d Derivation) admits(kind agentv1.EffectKind, unit string) bool {
	if kind == effect.KindProbe {
		return d.admission.Declares(unit)
	}
	verb, _ := effect.SystemctlVerb(kind)
	switch kind {
	case effect.KindUnitStart, effect.KindUnitStop, effect.KindUnitRestart:
		_, admitted := d.admission.UnitControl(verb, unit)
		return admitted
	case effect.KindActuatorStart, effect.KindActuatorStop:
		_, admitted := d.admission.ActuatorControl(verb, unit)
		return admitted
	}
	return false
}
