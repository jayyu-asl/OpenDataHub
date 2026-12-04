package agentclient_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

type call struct {
	path      string
	arguments []string
}

type recorder struct {
	calls  []call
	answer map[string]string
	fail   map[string]error
}

func (r *recorder) run(ctx context.Context, path string, arguments ...string) (string, string, error) {
	r.calls = append(r.calls, call{path: path, arguments: arguments})
	key := path + " " + strings.Join(arguments, " ")
	if failure, found := r.fail[key]; found {
		return "", failure.Error(), failure
	}
	return r.answer[key], "", nil
}

func TestAnArgvLikeTargetIsPolicyRefusedWithoutExecution(t *testing.T) {
	refused := []struct {
		name   string
		work   *agentv1.Effect
		probe  string
		reason string
	}{
		{
			name:   "an argv-like instance",
			work:   &agentv1.Effect{Kind: effect.KindUnitRestart, Unit: "odh-hdfs-$(reboot).service"},
			probe:  effect.ProbeUnitActive,
			reason: "an argv",
		},
		{
			name:   "a shell",
			work:   &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-hdfs-datanode.service; reboot"},
			probe:  effect.ProbeUnitActive,
			reason: "a shell",
		},
		{
			name:   "a path",
			work:   &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "/bin/sh"},
			probe:  effect.ProbeUnitActive,
			reason: "a path",
		},
		{
			name:   "an unknown family",
			work:   &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-unknown-datanode.service"},
			probe:  effect.ProbeUnitActive,
			reason: "an unknown family",
		},
		{
			name:   "a unit outside the pattern",
			work:   &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "datanode"},
			probe:  effect.ProbeUnitActive,
			reason: "a bare unit name",
		},
		{
			name:   "an actuator unit named as a unit",
			work:   &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-hdfs-actuator@nn1.service"},
			probe:  effect.ProbeUnitActive,
			reason: "an actuator unit",
		},
		{
			name:   "a principal",
			work:   &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-hdfs-datanode.service", Target: "root"},
			probe:  effect.ProbeUnitActive,
			reason: "a principal",
		},
		{
			name:   "no effect",
			work:   &agentv1.Effect{},
			probe:  effect.ProbeUnitActive,
			reason: "an unspecified effect",
		},
		{
			name:   "an unknown probe",
			work:   &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-hdfs-datanode.service"},
			probe:  "no_such_probe",
			reason: "an unknown probe",
		},
	}

	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			commands := &recorder{}
			executor := agentclient.Executor{Run: commands.run}
			worked := executor.Execute(context.Background(), tc.work, tc.probe)
			if worked.RefusalKind != effect.RefusalPolicyRefused {
				t.Fatalf("%s = %+v, want policy_refused", tc.reason, worked)
			}
			if len(commands.calls) != 0 {
				t.Fatalf("%s executed %+v, want no execution", tc.reason, commands.calls)
			}
		})
	}
}

func TestAnEffectBecomesALiteralCommandAndItsDeclaredProbe(t *testing.T) {
	commands := &recorder{answer: map[string]string{effect.SystemctlPath + " is-active odh-hdfs-datanode.service": "active\n"}}
	executor := agentclient.Executor{Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitRestart,
		Unit: effect.UnitName("hdfs", "datanode"),
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want no refusal", worked)
	}
	if worked.ObservedState != effect.StateActive || worked.Probe != effect.ProbeUnitActive {
		t.Fatalf("worked = %+v, want the observed active probe", worked)
	}
	want := []call{
		{path: "/usr/bin/systemctl", arguments: []string{"restart", "odh-hdfs-datanode.service"}},
		{path: "/usr/bin/systemctl", arguments: []string{"is-active", "odh-hdfs-datanode.service"}},
	}
	if len(commands.calls) != len(want) {
		t.Fatalf("commands = %+v, want %+v", commands.calls, want)
	}
	for index, expected := range want {
		if commands.calls[index].path != expected.path || strings.Join(commands.calls[index].arguments, " ") != strings.Join(expected.arguments, " ") {
			t.Fatalf("command %d = %+v, want %+v", index, commands.calls[index], expected)
		}
	}
}

func TestANativeFailureIsCommandFailedWithADigestOfTheError(t *testing.T) {
	commands := &recorder{fail: map[string]error{
		effect.SystemctlPath + " start odh-hive-metastore.service": errors.New("Failed to connect to bus: Host is down"),
	}}
	executor := agentclient.Executor{Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: effect.UnitName("hive", "metastore"),
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != effect.RefusalCommandFailed {
		t.Fatalf("worked = %+v, want command_failed", worked)
	}
	if !strings.HasPrefix(worked.ObservedState, "native_error=") || len(worked.ObservedState) != len("native_error=")+64 {
		t.Fatalf("observed state = %q, want a digest of the native error", worked.ObservedState)
	}
}

func TestAPermissionRefusalNamesTheMissingPrivilege(t *testing.T) {
	commands := &recorder{fail: map[string]error{
		effect.SystemctlPath + " start odh-hdfs-datanode.service": errors.New("sudo: a password is required"),
	}}
	executor := agentclient.Executor{Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: effect.UnitName("hdfs", "datanode"),
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want policy_refused", worked)
	}
	if len(worked.MissingPrivileges) != 1 || worked.MissingPrivileges[0] != "/usr/bin/systemctl start odh-hdfs-datanode.service" {
		t.Fatalf("missing privileges = %+v, want the literal command line", worked.MissingPrivileges)
	}
}

func TestAProbeThatContradictsTheDeclaredStateIsTheWrongTargetState(t *testing.T) {
	commands := &recorder{answer: map[string]string{effect.SystemctlPath + " is-active odh-hdfs-datanode.service": "inactive\n"}}
	executor := agentclient.Executor{Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: effect.UnitName("hdfs", "datanode"),
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != effect.RefusalWrongTargetState {
		t.Fatalf("worked = %+v, want wrong_target_state", worked)
	}
	if worked.ObservedState != effect.StateInactive {
		t.Fatalf("observed state = %q, want the native observation", worked.ObservedState)
	}
}

func TestThePatroniCallIsTypedAndReportsTheNativeRole(t *testing.T) {
	executor := agentclient.Executor{
		Run: (&recorder{}).run,
		Get: func(ctx context.Context, address string) ([]byte, error) {
			return []byte(`{"role":"leader"}`), nil
		},
	}
	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind:   effect.KindPatroniCall,
		Target: effect.PatroniTarget,
	}, effect.ProbePatroniLeader)
	if worked.RefusalKind != "" || worked.ObservedState != effect.StateLeader {
		t.Fatalf("worked = %+v, want the observed leader role", worked)
	}

	unavailable := agentclient.Executor{
		Run: (&recorder{}).run,
		Get: func(ctx context.Context, address string) ([]byte, error) {
			return nil, errors.New("connection refused")
		},
	}
	worked = unavailable.Execute(context.Background(), &agentv1.Effect{
		Kind:   effect.KindPatroniCall,
		Target: effect.PatroniTarget,
	}, effect.ProbePatroniLeader)
	if worked.RefusalKind != effect.RefusalCommandFailed {
		t.Fatalf("worked = %+v, want command_failed when Patroni is unavailable", worked)
	}

	refused := executor.Execute(context.Background(), &agentv1.Effect{
		Kind:   effect.KindPatroniCall,
		Target: "patroni/switchover?candidate=x",
	}, effect.ProbePatroniLeader)
	if refused.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want policy_refused for an unknown target", refused)
	}
}
