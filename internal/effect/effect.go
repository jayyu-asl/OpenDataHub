package effect

import agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"

const (
	KindUnspecified   = agentv1.EffectKind_EFFECT_KIND_UNSPECIFIED
	KindUnitStart     = agentv1.EffectKind_EFFECT_KIND_UNIT_START
	KindUnitStop      = agentv1.EffectKind_EFFECT_KIND_UNIT_STOP
	KindUnitRestart   = agentv1.EffectKind_EFFECT_KIND_UNIT_RESTART
	KindActuatorStart = agentv1.EffectKind_EFFECT_KIND_ACTUATOR_START
	KindActuatorStop  = agentv1.EffectKind_EFFECT_KIND_ACTUATOR_STOP
	KindProbe         = agentv1.EffectKind_EFFECT_KIND_PROBE
	KindPatroniCall   = agentv1.EffectKind_EFFECT_KIND_PATRONI_CALL
	KindPrivilegeList = agentv1.EffectKind_EFFECT_KIND_PRIVILEGE_LIST
)

const (
	ProbeUnitActive          = "unit_active"
	ProbeUnitInactive        = "unit_inactive"
	ProbeActuatorResult      = "actuator_result"
	ProbePatroniLeader       = "patroni_leader"
	ProbePatroniReplica      = "patroni_replica"
	ProbeEffectivePrivileges = "effective_privileges"
	ProbeAccountPresent      = "account_present"
	ProbePathPresent         = "path_present"
	ProbeAgentEnrolled       = "agent_enrolled"
)

const (
	RefusalPolicyRefused    = "policy_refused"
	RefusalCommandFailed    = "command_failed"
	RefusalWrongTargetState = "wrong_target_state"
)

const (
	OutcomeObserved = "observed"
	OutcomeFailed   = "failed"
)

const PatroniTarget = "patroni"

const (
	StateActive   = "active"
	StateInactive = "inactive"
	StateLeader   = "leader"
	StateReplica  = "replica"
	StatePresent  = "present"
	StateAbsent   = "absent"
	StateEnrolled = "enrolled"
	StatePending  = "pending"

	StateListed                = "listed"
	StateNoEffectivePrivileges = "no_effective_privileges"
	StateListingUnreadable     = "listing_unreadable"
)

var Families = []string{
	"hdfs",
	"zookeeper",
	"yarn",
	"hive",
	"ranger",
	"trino",
	"airflow",
	"patroni",
	"postgres",
	"etcd",
	"haproxy",
}

var probes = map[string]struct{}{
	ProbeUnitActive:          {},
	ProbeUnitInactive:        {},
	ProbeActuatorResult:      {},
	ProbePatroniLeader:       {},
	ProbePatroniReplica:      {},
	ProbeEffectivePrivileges: {},
	ProbeAccountPresent:      {},
	ProbePathPresent:         {},
	ProbeAgentEnrolled:       {},
}

var refusalKinds = map[string]struct{}{
	RefusalPolicyRefused:    {},
	RefusalCommandFailed:    {},
	RefusalWrongTargetState: {},
}

var outcomes = map[string]struct{}{
	OutcomeObserved: {},
	OutcomeFailed:   {},
}

type TypedEffect struct {
	Kind   agentv1.EffectKind
	Unit   string
	Target string
}

func AdmittedFamily(family string) bool {
	for _, admitted := range Families {
		if admitted == family {
			return true
		}
	}
	return false
}

func ProbeKnown(probe string) bool {
	_, found := probes[probe]
	return found
}

func RefusalKnown(kind string) bool {
	_, found := refusalKinds[kind]
	return found
}

func OutcomeKnown(outcome string) bool {
	_, found := outcomes[outcome]
	return found
}

func KindName(kind agentv1.EffectKind) string {
	switch kind {
	case KindUnitStart:
		return "unit_start"
	case KindUnitStop:
		return "unit_stop"
	case KindUnitRestart:
		return "unit_restart"
	case KindActuatorStart:
		return "actuator_start"
	case KindActuatorStop:
		return "actuator_stop"
	case KindProbe:
		return "probe"
	case KindPatroniCall:
		return "patroni_call"
	case KindPrivilegeList:
		return "privilege_list"
	}
	return ""
}

func Derive(probe, desiredState, family, instance string) (TypedEffect, bool) {
	switch probe {
	case ProbeUnitActive:
		switch {
		case wantsRestart(desiredState):
			return TypedEffect{Kind: KindUnitRestart, Unit: UnitName(family, instance)}, true
		case wantsRunning(desiredState):
			return TypedEffect{Kind: KindUnitStart, Unit: UnitName(family, instance)}, true
		}
		return TypedEffect{Kind: KindProbe, Unit: UnitName(family, instance)}, true
	case ProbeUnitInactive:
		if wantsStopped(desiredState) {
			return TypedEffect{Kind: KindUnitStop, Unit: UnitName(family, instance)}, true
		}
		return TypedEffect{Kind: KindProbe, Unit: UnitName(family, instance)}, true
	case ProbeActuatorResult:
		switch {
		case wantsRunning(desiredState):
			return TypedEffect{Kind: KindActuatorStart, Unit: ActuatorUnitName(family, instance)}, true
		case wantsStopped(desiredState):
			return TypedEffect{Kind: KindActuatorStop, Unit: ActuatorUnitName(family, instance)}, true
		}
		return TypedEffect{Kind: KindProbe, Unit: ActuatorUnitName(family, instance)}, true
	case ProbePatroniLeader, ProbePatroniReplica:
		return TypedEffect{Kind: KindPatroniCall, Target: PatroniTarget}, true
	case ProbeEffectivePrivileges:
		return TypedEffect{Kind: KindPrivilegeList}, true
	}
	return TypedEffect{}, false
}

func Satisfies(probe, desiredState, observedState string) bool {
	switch probe {
	case ProbeUnitActive:
		return wantsRunning(desiredState) && observedState == StateActive
	case ProbeUnitInactive:
		return wantsStopped(desiredState) && observedState == StateInactive
	case ProbeActuatorResult:
		if wantsRunning(desiredState) {
			return observedState == StateActive
		}
		return wantsStopped(desiredState) && observedState == StateInactive
	case ProbePatroniLeader:
		return wantsLeader(desiredState) && observedState == StateLeader
	case ProbePatroniReplica:
		return wantsReplica(desiredState) && observedState == StateReplica
	case ProbeEffectivePrivileges:
		return listingRead(observedState)
	case ProbeAccountPresent, ProbePathPresent:
		if wantsAbsent(desiredState) {
			return observedState == StateAbsent
		}
		return wantsPresent(desiredState) && observedState == StatePresent
	case ProbeAgentEnrolled:
		return wantsEnrolled(desiredState) && observedState == StateEnrolled
	}
	return false
}

func ProbeSatisfied(probe, observedState string) bool {
	switch probe {
	case ProbeUnitActive:
		return observedState == StateActive
	case ProbeUnitInactive:
		return observedState == StateInactive
	case ProbeActuatorResult:
		return observedState == StateActive || observedState == StateInactive
	case ProbePatroniLeader:
		return observedState == StateLeader
	case ProbePatroniReplica:
		return observedState == StateReplica
	case ProbeEffectivePrivileges:
		return listingRead(observedState)
	case ProbeAccountPresent, ProbePathPresent:
		return observedState == StatePresent || observedState == StateAbsent
	case ProbeAgentEnrolled:
		return observedState == StateEnrolled || observedState == StatePending
	}
	return false
}

func listingRead(observedState string) bool {
	switch observedState {
	case StateListed, StateNoEffectivePrivileges, StateListingUnreadable:
		return true
	}
	return false
}

func ObservedNotApplied(probe, desiredState, observedState string) bool {
	if !measuredState(observedState) {
		return false
	}
	return !Satisfies(probe, desiredState, observedState)
}

func measuredState(observedState string) bool {
	switch observedState {
	case StateActive, StateInactive, StateLeader, StateReplica, StatePresent, StateAbsent, StateEnrolled, StatePending,
		StateListed, StateNoEffectivePrivileges, StateListingUnreadable:
		return true
	}
	return false
}

func wantsPresent(desiredState string) bool {
	switch desiredState {
	case "present", "created", "installed", "placed":
		return true
	}
	return false
}

func wantsAbsent(desiredState string) bool {
	switch desiredState {
	case "absent", "removed":
		return true
	}
	return false
}

func wantsEnrolled(desiredState string) bool {
	switch desiredState {
	case "enrolled", "present":
		return true
	}
	return false
}

func wantsRunning(desiredState string) bool {
	switch desiredState {
	case "running", "started", "active":
		return true
	}
	return false
}

func wantsRestart(desiredState string) bool {
	switch desiredState {
	case "restarted", "restart", "restarting":
		return true
	}
	return false
}

func wantsStopped(desiredState string) bool {
	switch desiredState {
	case "stopped", "inactive", "absent", "stopping":
		return true
	}
	return false
}

func wantsLeader(desiredState string) bool {
	switch desiredState {
	case "leader", "running", "active":
		return true
	}
	return false
}

func wantsReplica(desiredState string) bool {
	switch desiredState {
	case "replica", "running", "active":
		return true
	}
	return false
}
