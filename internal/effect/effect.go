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
	KindRunCommand    = agentv1.EffectKind_EFFECT_KIND_RUN_COMMAND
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
	ProbePackageInstalled    = "package_installed"
	ProbeComponentInstalled  = "component_installed"
	ProbeComponentConfigured = "component_configured"
	ProbeComponentServing    = "component_serving"
	ProbeComponentDrained    = "component_drained"
	ProbeCommandCompleted    = "command_completed"
)

const (
	EffectSafelyRetransmittable = "safely_retransmittable"
	EffectObserveFirst          = "observe_first"
	EffectNonRetryable          = "non_retryable"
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

	StateInstalled    = "installed"
	StateConfigured   = "configured"
	StateUnconfigured = "unconfigured"
	StateServing      = "serving"
	StateStopped      = "stopped"
	StateDrained      = "drained"
	StateAdmitting    = "admitting"
	StateUnchanged    = "unchanged"
	StateCompleted    = "completed"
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
	ProbePackageInstalled:    {},
	ProbeComponentInstalled:  {},
	ProbeComponentConfigured: {},
	ProbeComponentServing:    {},
	ProbeComponentDrained:    {},
	ProbeCommandCompleted:    {},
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
	Argv   []string
	Stdin  []byte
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
	case KindRunCommand:
		return "run_command"
	}
	return ""
}

func Kind(probe, desiredState string) (agentv1.EffectKind, bool) {
	switch probe {
	case ProbeUnitActive:
		switch {
		case wantsRestart(desiredState):
			return KindUnitRestart, true
		case wantsRunning(desiredState):
			return KindUnitStart, true
		}
		return KindProbe, true
	case ProbeUnitInactive:
		if wantsStopped(desiredState) {
			return KindUnitStop, true
		}
		return KindProbe, true
	case ProbeActuatorResult:
		switch {
		case wantsRunning(desiredState):
			return KindActuatorStart, true
		case wantsStopped(desiredState):
			return KindActuatorStop, true
		}
		return KindProbe, true
	case ProbePatroniLeader, ProbePatroniReplica:
		return KindPatroniCall, true
	case ProbeEffectivePrivileges:
		return KindPrivilegeList, true
	}
	return KindUnspecified, false
}

func Satisfies(probe, desiredState, observedState string) bool {
	switch probe {
	case ProbeUnitActive:
		return (wantsRunning(desiredState) || wantsRestart(desiredState)) && observedState == StateActive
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
	case ProbeAccountPresent, ProbePathPresent, ProbePackageInstalled:
		if wantsAbsent(desiredState) {
			return observedState == StateAbsent
		}
		return wantsPresent(desiredState) && observedState == StatePresent
	case ProbeAgentEnrolled:
		return wantsEnrolled(desiredState) && observedState == StateEnrolled
	case ProbeComponentInstalled:
		if wantsAbsent(desiredState) {
			return observedState == StateAbsent
		}
		if observedState == StateUnchanged {
			return desiredState == StateInstalled
		}
		return (desiredState == StateInstalled || wantsPresent(desiredState)) && observedState == StateInstalled
	case ProbeComponentConfigured:
		return desiredState == StateConfigured && observedState == StateConfigured
	case ProbeComponentServing:
		if wantsStopped(desiredState) {
			return observedState == StateStopped
		}
		return desiredState == StateServing && observedState == StateServing
	case ProbeComponentDrained:
		return desiredState == StateDrained && observedState == StateDrained
	case ProbeCommandCompleted:
		return desiredState == StateCompleted && observedState == StateCompleted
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
	case ProbeAccountPresent, ProbePathPresent, ProbePackageInstalled:
		return observedState == StatePresent || observedState == StateAbsent
	case ProbeAgentEnrolled:
		return observedState == StateEnrolled || observedState == StatePending
	case ProbeComponentInstalled:
		return observedState == StateInstalled || observedState == StateUnchanged || observedState == StateAbsent
	case ProbeComponentConfigured:
		return observedState == StateConfigured || observedState == StateUnconfigured
	case ProbeComponentServing:
		return observedState == StateServing || observedState == StateStopped
	case ProbeComponentDrained:
		return observedState == StateDrained || observedState == StateAdmitting
	case ProbeCommandCompleted:
		return observedState == StateCompleted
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
		StateListed, StateNoEffectivePrivileges, StateListingUnreadable,
		StateInstalled, StateUnchanged, StateConfigured, StateUnconfigured, StateServing, StateStopped, StateDrained, StateAdmitting, StateCompleted:
		return true
	}
	return false
}

func wantsPresent(desiredState string) bool {
	switch desiredState {
	case "present", "created", "placed":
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
	case "enrolled":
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
