package agentclient_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	schemaPath     = "../../contracts/roles/role-manifest.schema.json"
	starterSetPath = "../../contracts/roles/starter-set.json"
)

type call struct {
	path      string
	arguments []string
}

func (c call) commandLine() string {
	return c.path + " " + strings.Join(c.arguments, " ")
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

func (r *recorder) privileged() []call {
	privileged := make([]call, 0, len(r.calls))
	for _, recorded := range r.calls {
		if recorded.path == entry.SudoPath {
			privileged = append(privileged, recorded)
		}
	}
	return privileged
}

func observedFor(probe string) string {
	if probe == effect.ProbeUnitInactive {
		return "inactive\n"
	}
	return "active\n"
}

func manifest(t *testing.T) rolemanifest.Manifest {
	t.Helper()

	loaded, err := rolemanifest.Load(starterSetPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}
	return loaded
}

func admission(t *testing.T) privilege.Admission {
	t.Helper()
	return privilege.Admit(manifest(t))
}

func emitted(t *testing.T) privilege.Emitted {
	t.Helper()

	bundles := map[string]privilege.Bundle{
		"hadoop":      {Identity: "hadoop-3.5.0", PayloadRoot: "/opt/odh/bundles"},
		"zookeeper":   {Identity: "zookeeper-3.9.3", PayloadRoot: "/opt/odh/bundles"},
		"hive":        {Identity: "hive-4.1.0", PayloadRoot: "/opt/odh/bundles"},
		"ranger":      {Identity: "ranger-2.6.0", PayloadRoot: "/opt/odh/bundles"},
		"trino":       {Identity: "trino-447", PayloadRoot: "/opt/odh/bundles"},
		"airflow":     {Identity: "airflow-2.10.5", PayloadRoot: "/opt/odh/bundles"},
		"odh-manager": {Identity: "odh-manager-2.0.0", PayloadRoot: "/opt/odh/bundles"},
		"odh-agent":   {Identity: "odh-agent-2.0.0", PayloadRoot: "/opt/odh/bundles"},
	}
	produced, err := privilege.Emit(manifest(t), func(artifact string) (privilege.Bundle, error) {
		bundle, declared := bundles[artifact]
		if !declared {
			return privilege.Bundle{}, os.ErrNotExist
		}
		return bundle, nil
	})
	if err != nil {
		t.Fatalf("emit the privilege artifacts: %v", err)
	}
	return produced
}

func emittedEntry(t *testing.T, produced privilege.Emitted, principal, text string) privilege.Entry {
	t.Helper()

	for _, list := range produced.Lists {
		if list.Principal != principal {
			continue
		}
		for _, item := range list.Entries {
			if item.Text() != text {
				continue
			}
			if !strings.Contains(list.Sudoers, item.Line()) {
				t.Fatalf("the emitted list of principal %s does not carry the line %q", principal, item.Line())
			}
			return item
		}
	}
	t.Fatalf("the generator emitted no entry %q for principal %s", text, principal)
	return privilege.Entry{}
}

func TestEveryAdmittedEffectRunsTheEmittedEntryCharacterForCharacter(t *testing.T) {
	produced := emitted(t)
	admitted := admission(t)

	effects := []struct {
		name      string
		kind      agentv1.EffectKind
		unit      string
		probe     string
		principal string
		text      string
	}{
		{
			name:      "unit start",
			kind:      effect.KindUnitStart,
			unit:      "odh-namenode-nn1.service",
			probe:     effect.ProbeUnitActive,
			principal: privilege.PrincipalB,
			text:      "/usr/bin/systemctl start odh-namenode-nn1.service",
		},
		{
			name:      "unit stop",
			kind:      effect.KindUnitStop,
			unit:      "odh-journalnode-jn2.service",
			probe:     effect.ProbeUnitInactive,
			principal: privilege.PrincipalB,
			text:      "/usr/bin/systemctl stop odh-journalnode-jn2.service",
		},
		{
			name:      "unit restart",
			kind:      effect.KindUnitRestart,
			unit:      "odh-zookeeper-voter-zk3.service",
			probe:     effect.ProbeUnitActive,
			principal: privilege.PrincipalB,
			text:      "/usr/bin/systemctl restart odh-zookeeper-voter-zk3.service",
		},
		{
			name:      "actuator start",
			kind:      effect.KindActuatorStart,
			unit:      "odh-hdfs-actuator-namenode-transition-to-active@nn1.service",
			probe:     effect.ProbeActuatorResult,
			principal: privilege.PrincipalB,
			text:      "/usr/bin/systemctl start odh-hdfs-actuator-namenode-transition-to-active@nn1.service",
		},
		{
			name:      "actuator stop",
			kind:      effect.KindActuatorStop,
			unit:      "odh-yarn-actuator-resourcemanager-refresh-queues@rm2.service",
			probe:     effect.ProbeActuatorResult,
			principal: privilege.PrincipalB,
			text:      "/usr/bin/systemctl stop odh-yarn-actuator-resourcemanager-refresh-queues@rm2.service",
		},
		{
			name:      "management unit restart",
			kind:      effect.KindUnitRestart,
			unit:      "odh-manager.service",
			probe:     effect.ProbeUnitActive,
			principal: privilege.PrincipalA,
			text:      "/usr/bin/systemctl restart odh-manager.service",
		},
	}

	for _, tc := range effects {
		t.Run(tc.name, func(t *testing.T) {
			generated := emittedEntry(t, produced, tc.principal, tc.text)
			commands := &recorder{answer: map[string]string{
				effect.SystemctlPath + " is-active " + tc.unit: observedFor(tc.probe),
			}}
			executor := agentclient.Executor{Admission: admitted, Run: commands.run}

			worked := executor.Execute(context.Background(), &agentv1.Effect{Kind: tc.kind, Unit: tc.unit}, tc.probe)
			if worked.RefusalKind != "" {
				t.Fatalf("worked = %+v, want the admitted effect to run", worked)
			}

			privileged := commands.privileged()
			if len(privileged) != 1 {
				t.Fatalf("privileged commands = %+v, want exactly one", privileged)
			}
			if privileged[0].path != entry.SudoPath || privileged[0].arguments[0] != entry.NonInteractive {
				t.Fatalf("privileged command = %+v, want %s %s first", privileged[0], entry.SudoPath, entry.NonInteractive)
			}
			if got := strings.Join(privileged[0].arguments[1:], " "); got != generated.Text() {
				t.Fatalf("the executed command line %q is not the emitted entry %q", got, generated.Text())
			}
			if len(commands.calls) != 2 || commands.calls[1].path != effect.SystemctlPath {
				t.Fatalf("commands = %+v, want one privileged command and one unprivileged probe", commands.calls)
			}
		})
	}
}

func TestAVariableCountUnitRunsOnlyWhatTheWildcardEntryGrants(t *testing.T) {
	produced := emitted(t)
	generated := emittedEntry(t, produced, privilege.PrincipalB, "/usr/bin/systemctl start odh-datanode-*.service")

	commands := &recorder{answer: map[string]string{
		effect.SystemctlPath + " is-active odh-datanode-dn7.service": "active\n",
	}}
	executor := agentclient.Executor{Admission: admission(t), Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: "odh-datanode-dn7.service",
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want the variable-count unit to run", worked)
	}

	privileged := commands.privileged()
	if len(privileged) != 1 {
		t.Fatalf("privileged commands = %+v, want exactly one", privileged)
	}
	executed := strings.Join(privileged[0].arguments[1:], " ")
	prefix, suffix, found := strings.Cut(generated.Text(), "*")
	if !found {
		t.Fatalf("the emitted entry %q carries no wildcard", generated.Text())
	}
	if !strings.HasPrefix(executed, prefix) || !strings.HasSuffix(executed, suffix) {
		t.Fatalf("the executed command line %q is outside the emitted wildcard entry %q", executed, generated.Text())
	}
	if executed != "/usr/bin/systemctl start odh-datanode-dn7.service" {
		t.Fatalf("the executed command line = %q, want the concrete unit", executed)
	}
}

func TestAnUnadmittedEffectIsPolicyRefusedWithoutExecution(t *testing.T) {
	refused := []struct {
		name      string
		work      *agentv1.Effect
		probe     string
		operation string
		observed  string
	}{
		{
			name:      "an argv-like instance",
			work:      &agentv1.Effect{Kind: effect.KindUnitRestart, Unit: "odh-namenode-$(reboot).service"},
			probe:     effect.ProbeUnitActive,
			operation: "unit_restart",
			observed:  "refused_target",
		},
		{
			name:      "a shell",
			work:      &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-namenode-nn1.service; reboot"},
			probe:     effect.ProbeUnitActive,
			operation: "unit_start",
			observed:  "refused_target",
		},
		{
			name:      "a path",
			work:      &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "/bin/sh"},
			probe:     effect.ProbeUnitActive,
			operation: "unit_start",
			observed:  "refused_target",
		},
		{
			name:      "a unit the manifest does not declare",
			work:      &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-hdfs-datanode.service"},
			probe:     effect.ProbeUnitActive,
			operation: "unit_start",
			observed:  "refused_target",
		},
		{
			name:      "an instance outside the fixed vocabulary",
			work:      &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-namenode-nn3.service"},
			probe:     effect.ProbeUnitActive,
			operation: "unit_start",
			observed:  "refused_target",
		},
		{
			name:      "a bare unit name",
			work:      &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "namenode"},
			probe:     effect.ProbeUnitActive,
			operation: "unit_start",
			observed:  "refused_target",
		},
		{
			name:      "an actuator unit named as a unit",
			work:      &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-hdfs-actuator-namenode-transition-to-active@nn1.service"},
			probe:     effect.ProbeUnitActive,
			operation: "unit_start",
			observed:  "refused_target",
		},
		{
			name:      "a role unit named as an actuator unit",
			work:      &agentv1.Effect{Kind: effect.KindActuatorStart, Unit: "odh-namenode-nn1.service"},
			probe:     effect.ProbeActuatorResult,
			operation: "actuator_start",
			observed:  "refused_target",
		},
		{
			name:      "an actuator unit the manifest does not declare",
			work:      &agentv1.Effect{Kind: effect.KindActuatorStart, Unit: "odh-hdfs-actuator@nn1.service"},
			probe:     effect.ProbeActuatorResult,
			operation: "actuator_start",
			observed:  "refused_target",
		},
		{
			name:      "a principal",
			work:      &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-namenode-nn1.service", Target: "root"},
			probe:     effect.ProbeUnitActive,
			operation: "unit_start",
			observed:  "refused_target",
		},
		{
			name:      "no effect",
			work:      &agentv1.Effect{},
			probe:     effect.ProbeUnitActive,
			operation: "",
			observed:  "unknown_effect",
		},
		{
			name:      "an unknown probe",
			work:      &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-namenode-nn1.service"},
			probe:     "no_such_probe",
			operation: "unit_start",
			observed:  "unknown_probe",
		},
	}

	admitted := admission(t)
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			commands := &recorder{}
			executor := agentclient.Executor{Admission: admitted, Run: commands.run}

			worked := executor.Execute(context.Background(), tc.work, tc.probe)
			if worked.RefusalKind != effect.RefusalPolicyRefused {
				t.Fatalf("worked = %+v, want policy_refused", worked)
			}
			if worked.Operation != tc.operation {
				t.Fatalf("operation = %q, want %q", worked.Operation, tc.operation)
			}
			if worked.ObservedState != tc.observed {
				t.Fatalf("observed state = %q, want %q", worked.ObservedState, tc.observed)
			}
			if worked.Command != "" || worked.MissingList != "" || len(worked.MissingPrivileges) != 0 {
				t.Fatalf("worked = %+v, want no command and no list for an effect that was never attempted", worked)
			}
			if len(commands.calls) != 0 {
				t.Fatalf("executed %+v, want no execution", commands.calls)
			}
		})
	}
}

func TestAHostMissingTheEntryIsAPolicyRefusalNamingTheOperationTheCommandAndTheList(t *testing.T) {
	produced := emitted(t)
	admitted := admission(t)

	refusals := []struct {
		name        string
		kind        agentv1.EffectKind
		unit        string
		probe       string
		operation   string
		principal   string
		entry       string
		missingList string
		denial      string
	}{
		{
			name:        "a data-plane unit",
			kind:        effect.KindUnitStart,
			unit:        "odh-namenode-nn1.service",
			probe:       effect.ProbeUnitActive,
			operation:   "unit_start",
			principal:   privilege.PrincipalB,
			entry:       "/usr/bin/systemctl start odh-namenode-nn1.service",
			missingList: "odh-agent",
			denial:      "sudo: a password is required",
		},
		{
			name:        "an actuator unit",
			kind:        effect.KindActuatorStop,
			unit:        "odh-hdfs-actuator-namenode-transition-to-active@nn2.service",
			probe:       effect.ProbeActuatorResult,
			operation:   "actuator_stop",
			principal:   privilege.PrincipalB,
			entry:       "/usr/bin/systemctl stop odh-hdfs-actuator-namenode-transition-to-active@nn2.service",
			missingList: "odh-agent",
			denial:      "sudo: Sorry, user odh-agent is not allowed to execute '/usr/bin/systemctl stop odh-hdfs-actuator-namenode-transition-to-active@nn2.service' as root on node-a.",
		},
		{
			name:        "a management unit",
			kind:        effect.KindUnitRestart,
			unit:        "odh-manager.service",
			probe:       effect.ProbeUnitActive,
			operation:   "unit_restart",
			principal:   privilege.PrincipalA,
			entry:       "/usr/bin/systemctl restart odh-manager.service",
			missingList: "odh-manager",
			denial:      "sudo: a password is required",
		},
	}

	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			generated := emittedEntry(t, produced, tc.principal, tc.entry)
			commands := &recorder{fail: map[string]error{
				entry.SudoPath + " " + entry.NonInteractive + " " + tc.entry: errors.New(tc.denial),
			}}
			executor := agentclient.Executor{Admission: admitted, Run: commands.run}

			worked := executor.Execute(context.Background(), &agentv1.Effect{Kind: tc.kind, Unit: tc.unit}, tc.probe)
			if worked.RefusalKind != effect.RefusalPolicyRefused {
				t.Fatalf("worked = %+v, want policy_refused", worked)
			}
			if worked.Operation != tc.operation {
				t.Fatalf("operation = %q, want %q", worked.Operation, tc.operation)
			}
			if worked.Command != generated.Text() {
				t.Fatalf("command = %q, want the emitted entry %q", worked.Command, generated.Text())
			}
			if worked.MissingList != tc.missingList {
				t.Fatalf("missing list = %q, want %q", worked.MissingList, tc.missingList)
			}
			if len(worked.MissingPrivileges) != 1 || worked.MissingPrivileges[0] != generated.Text() {
				t.Fatalf("missing privileges = %+v, want the literal command line", worked.MissingPrivileges)
			}
			if len(commands.calls) != 1 {
				t.Fatalf("commands = %+v, want the refused command and no probe", commands.calls)
			}
		})
	}
}

func TestAFailureSudoDidNotDenyIsNeverAPolicyRefusal(t *testing.T) {
	attempted := "/usr/bin/systemctl start odh-namenode-nn1.service"

	failures := []struct {
		name   string
		stderr string
	}{
		{name: "the command ran and its own service refused it", stderr: "Job for odh-namenode-nn1.service failed: Permission denied"},
		{name: "the command ran and needed another identity", stderr: "systemctl: must be root to start units"},
		{name: "the command ran and wanted a password", stderr: "Failed to connect to bus: Interactive authentication required"},
		{name: "sudo could not execute the command", stderr: "sudo: /usr/bin/systemctl: command not found"},
		{name: "sudo answered in another language", stderr: "sudo: se requiere una contraseña"},
		{name: "sudo refused for a reason no denial states", stderr: "sudo: effective uid is not 0"},
	}

	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			commands := &recorder{fail: map[string]error{
				entry.SudoPath + " " + entry.NonInteractive + " " + attempted: errors.New(tc.stderr),
			}}
			executor := agentclient.Executor{Admission: admission(t), Run: commands.run}

			worked := executor.Execute(context.Background(), &agentv1.Effect{
				Kind: effect.KindUnitStart,
				Unit: "odh-namenode-nn1.service",
			}, effect.ProbeUnitActive)
			if worked.RefusalKind != effect.RefusalCommandFailed {
				t.Fatalf("worked = %+v, want command_failed for %q", worked, tc.stderr)
			}
			if worked.Command != attempted {
				t.Fatalf("command = %q, want the literal command line that failed", worked.Command)
			}
			if worked.MissingList != "" || len(worked.MissingPrivileges) != 0 {
				t.Fatalf("worked = %+v, want no missing list: nothing was refused by policy", worked)
			}
			if len(commands.calls) != 1 {
				t.Fatalf("commands = %+v, want the failed command and no probe", commands.calls)
			}
		})
	}
}

func TestAFailureToObserveIsNeverAPolicyRefusal(t *testing.T) {
	commands := &recorder{
		answer: map[string]string{},
		fail: map[string]error{
			effect.SystemctlPath + " is-active odh-namenode-nn1.service": errors.New("Failed to connect to bus: Permission denied"),
		},
	}
	executor := agentclient.Executor{Admission: admission(t), Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: "odh-namenode-nn1.service",
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != effect.RefusalCommandFailed {
		t.Fatalf("worked = %+v, want command_failed: the effect ran and the probe failed", worked)
	}
	if worked.Command != "/usr/bin/systemctl start odh-namenode-nn1.service" {
		t.Fatalf("command = %q, want the literal command line that ran", worked.Command)
	}
	if worked.MissingList != "" || len(worked.MissingPrivileges) != 0 {
		t.Fatalf("worked = %+v, want no missing list for an unprivileged probe failure", worked)
	}
}

func TestARefusalThatIsNotAPolicyRefusalNamesTheOperationAndTheCommand(t *testing.T) {
	commands := &recorder{answer: map[string]string{
		effect.SystemctlPath + " is-active odh-namenode-nn1.service": "inactive\n",
	}}
	executor := agentclient.Executor{Admission: admission(t), Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: "odh-namenode-nn1.service",
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != effect.RefusalWrongTargetState {
		t.Fatalf("worked = %+v, want wrong_target_state", worked)
	}
	if worked.Operation != "unit_start" {
		t.Fatalf("operation = %q, want unit_start", worked.Operation)
	}
	if worked.Command != "/usr/bin/systemctl start odh-namenode-nn1.service" {
		t.Fatalf("command = %q, want the literal command line that ran", worked.Command)
	}
	if worked.MissingList != "" || len(worked.MissingPrivileges) != 0 {
		t.Fatalf("worked = %+v, want no missing list: the host permitted the command", worked)
	}
}

type unitHost struct {
	state string
	deny  bool
	calls []call
}

func (h *unitHost) run(_ context.Context, path string, arguments ...string) (string, string, error) {
	recorded := call{path: path, arguments: arguments}
	h.calls = append(h.calls, recorded)
	if path == entry.SudoPath && h.deny {
		denial := "sudo: Sorry, user odh-agent is not allowed to execute '" + strings.Join(arguments[1:], " ") + "' as root on node-a."
		return "", denial, errors.New("exit status 1")
	}
	if path == entry.SudoPath {
		if len(arguments) == 4 && arguments[2] == "start" {
			h.state = effect.StateActive
		}
		return "", "", nil
	}
	if path == effect.SystemctlPath && len(arguments) == 2 && arguments[0] == "is-active" {
		return h.state + "\n", "", nil
	}
	return "", "", errors.New("the host was asked to run " + recorded.commandLine())
}

func TestAPolicyRefusalLeavesTheTargetStateUnchanged(t *testing.T) {
	refused := &unitHost{state: effect.StateInactive, deny: true}
	executor := agentclient.Executor{Admission: admission(t), Run: refused.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: "odh-namenode-nn1.service",
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want policy_refused", worked)
	}
	if refused.state != effect.StateInactive {
		t.Fatalf("target state = %q, want it unchanged: the command was refused before it ran", refused.state)
	}
	if len(refused.calls) != 1 {
		t.Fatalf("commands = %+v, want the refused command and nothing else", refused.calls)
	}

	permitted := &unitHost{state: effect.StateInactive}
	allowed := agentclient.Executor{Admission: admission(t), Run: permitted.run}
	if worked := allowed.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: "odh-namenode-nn1.service",
	}, effect.ProbeUnitActive); worked.RefusalKind != "" || worked.ObservedState != effect.StateActive {
		t.Fatalf("worked = %+v, want the permitted command to change the target state", worked)
	}
	if permitted.state != effect.StateActive {
		t.Fatalf("target state = %q, want active after the permitted command", permitted.state)
	}
}

func admittedControls(t *testing.T) string {
	t.Helper()

	texts := make([]string, 0, 64)
	for _, control := range admission(t).Controls() {
		texts = append(texts, control.Account+" "+control.Text())
	}
	return strings.Join(texts, "\n")
}

func emittedLists(t *testing.T) string {
	t.Helper()

	lists := make([]string, 0, 2)
	for _, list := range emitted(t).Lists {
		lists = append(lists, list.Account+"\n"+list.Sudoers)
	}
	return strings.Join(lists, "\n")
}

func TestATimeoutAndItsRetryRunTheSameEntryAndWidenNothing(t *testing.T) {
	admitted := admission(t)
	controls := admittedControls(t)
	lists := emittedLists(t)
	attempted := entry.SudoPath + " " + entry.NonInteractive + " /usr/bin/systemctl start odh-namenode-nn1.service"
	work := &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-namenode-nn1.service"}

	timedOut := &recorder{fail: map[string]error{attempted: context.DeadlineExceeded}}
	first := agentclient.Executor{Admission: admitted, Run: timedOut.run}
	if worked := first.Execute(context.Background(), work, effect.ProbeUnitActive); worked.RefusalKind != effect.RefusalCommandFailed {
		t.Fatalf("the timed-out attempt = %+v, want command_failed", worked)
	}

	retried := &recorder{answer: map[string]string{
		effect.SystemctlPath + " is-active odh-namenode-nn1.service": "active\n",
	}}
	second := agentclient.Executor{Admission: admitted, Run: retried.run}
	if worked := second.Execute(context.Background(), work, effect.ProbeUnitActive); worked.RefusalKind != "" {
		t.Fatalf("the retry = %+v, want the same effect to run", worked)
	}

	if len(timedOut.calls) != 1 || len(retried.calls) != 2 {
		t.Fatalf("commands = %+v / %+v, want the same single entry before and after the timeout", timedOut.calls, retried.calls)
	}
	if timedOut.calls[0].commandLine() != retried.calls[0].commandLine() {
		t.Fatalf("the retry ran %q, want the entry of the first attempt %q", retried.calls[0].commandLine(), timedOut.calls[0].commandLine())
	}
	if got := admittedControls(t); got != controls {
		t.Fatalf("the admitted controls changed after a timeout:\n%s\n%s", controls, got)
	}
	if got := emittedLists(t); got != lists {
		t.Fatalf("the emitted lists changed after a timeout:\n%s\n%s", lists, got)
	}
}

func TestANativeFailureIsCommandFailedWithADigestOfTheError(t *testing.T) {
	commands := &recorder{fail: map[string]error{
		entry.SudoPath + " -n /usr/bin/systemctl start odh-hive-metastore-hms1.service": errors.New("Failed to connect to bus: Host is down"),
	}}
	executor := agentclient.Executor{Admission: admission(t), Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: "odh-hive-metastore-hms1.service",
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != effect.RefusalCommandFailed {
		t.Fatalf("worked = %+v, want command_failed", worked)
	}
	if !strings.HasPrefix(worked.ObservedState, "native_error=") || len(worked.ObservedState) != len("native_error=")+64 {
		t.Fatalf("observed state = %q, want a digest of the native error", worked.ObservedState)
	}
	if worked.Command != "/usr/bin/systemctl start odh-hive-metastore-hms1.service" {
		t.Fatalf("command = %q, want the literal command line that failed", worked.Command)
	}
	if worked.MissingList != "" || len(worked.MissingPrivileges) != 0 {
		t.Fatalf("worked = %+v, want no missing list for a command the host permitted", worked)
	}
}

func TestAProbeThatContradictsTheDeclaredStateIsTheWrongTargetState(t *testing.T) {
	commands := &recorder{answer: map[string]string{
		effect.SystemctlPath + " is-active odh-namenode-nn1.service": "inactive\n",
	}}
	executor := agentclient.Executor{Admission: admission(t), Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: "odh-namenode-nn1.service",
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != effect.RefusalWrongTargetState {
		t.Fatalf("worked = %+v, want wrong_target_state", worked)
	}
	if worked.ObservedState != effect.StateInactive {
		t.Fatalf("observed state = %q, want the native observation", worked.ObservedState)
	}
}

func TestAProbeAndThePatroniCallRunUnprivileged(t *testing.T) {
	commands := &recorder{answer: map[string]string{
		effect.SystemctlPath + " is-active odh-namenode-nn1.service": "active\n",
	}}
	executor := agentclient.Executor{Admission: admission(t), Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindProbe,
		Unit: "odh-namenode-nn1.service",
	}, effect.ProbeUnitActive)
	if worked.RefusalKind != "" || worked.ObservedState != effect.StateActive {
		t.Fatalf("worked = %+v, want the observed active state", worked)
	}
	if len(commands.calls) != 1 || commands.calls[0].path != effect.SystemctlPath {
		t.Fatalf("commands = %+v, want one unprivileged probe", commands.calls)
	}

	patroni := &recorder{}
	leader := agentclient.Executor{
		Admission: admission(t),
		Run:       patroni.run,
		Get: func(ctx context.Context, address string) ([]byte, error) {
			return []byte(`{"role":"leader"}`), nil
		},
	}
	worked = leader.Execute(context.Background(), &agentv1.Effect{
		Kind:   effect.KindPatroniCall,
		Target: effect.PatroniTarget,
	}, effect.ProbePatroniLeader)
	if worked.RefusalKind != "" || worked.ObservedState != effect.StateLeader {
		t.Fatalf("worked = %+v, want the observed leader role", worked)
	}
	if len(patroni.calls) != 0 {
		t.Fatalf("commands = %+v, want the Patroni call to run no command", patroni.calls)
	}

	unavailable := agentclient.Executor{
		Admission: admission(t),
		Run:       patroni.run,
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

	refused := leader.Execute(context.Background(), &agentv1.Effect{
		Kind:   effect.KindPatroniCall,
		Target: "patroni/switchover?candidate=x",
	}, effect.ProbePatroniLeader)
	if refused.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want policy_refused for an unknown target", refused)
	}
}

func TestARefusedEffectStaysRefusedAndNothingWidens(t *testing.T) {
	admitted := admission(t)
	commands := &recorder{}
	executor := agentclient.Executor{Admission: admitted, Run: commands.run}
	undeclared := &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-hdfs-datanode.service"}

	for attempt := 1; attempt <= 2; attempt++ {
		worked := executor.Execute(context.Background(), undeclared, effect.ProbeUnitActive)
		if worked.RefusalKind != effect.RefusalPolicyRefused {
			t.Fatalf("attempt %d = %+v, want policy_refused", attempt, worked)
		}
	}
	if len(commands.calls) != 0 {
		t.Fatalf("commands = %+v, want no execution after a refusal", commands.calls)
	}

	refusing := &recorder{fail: map[string]error{
		entry.SudoPath + " -n /usr/bin/systemctl start odh-namenode-nn1.service": errors.New("sudo: a password is required"),
	}}
	refused := agentclient.Executor{Admission: admitted, Run: refusing.run}
	if worked := refused.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindUnitStart,
		Unit: "odh-namenode-nn1.service",
	}, effect.ProbeUnitActive); worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want policy_refused", worked)
	}
	if _, admitted := admitted.UnitControl("start", "odh-hdfs-datanode.service"); admitted {
		t.Fatal("the admission widened after a refusal")
	}
	if worked := executor.Execute(context.Background(), undeclared, effect.ProbeUnitActive); worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want the same refusal after a host refusal", worked)
	}
}

func TestTheAgentHoldsNoWritePathToSudoers(t *testing.T) {
	packages := []string{
		"../../internal/agentclient",
		"../../internal/agentconfig",
		"../../internal/agentstore",
		"../../cmd/agent",
	}
	for _, directory := range packages {
		entries, err := os.ReadDir(directory)
		if err != nil {
			t.Fatalf("read %s: %v", directory, err)
		}
		for _, item := range entries {
			name := item.Name()
			if item.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			source, err := os.ReadFile(filepath.Join(directory, name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			for _, forbidden := range []string{"/etc/sudoers", "sudoers.d"} {
				if strings.Contains(string(source), forbidden) {
					t.Fatalf("%s/%s names %s: the Agent holds no path to it", directory, name, forbidden)
				}
			}
		}
	}
}

const agentListing = `Matching Defaults entries for odh-agent on node-a:
    !visiblepw, always_set_home, !requiretty

User odh-agent may run the following commands on node-a:
    (root) NOPASSWD: /usr/bin/systemctl start odh-datanode-*.service
    (root) NOPASSWD: /usr/bin/systemctl restart odh-namenode-nn1.service
`

func TestTheEffectivePrivilegesReadListsAndRunsNothing(t *testing.T) {
	commands := &recorder{answer: map[string]string{
		entry.SudoPath + " -n -l": agentListing,
	}}
	executor := agentclient.Executor{Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{Kind: effect.KindPrivilegeList}, effect.ProbeEffectivePrivileges)
	if worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want the read to be reported, never refused", worked)
	}
	if worked.ObservedState != effect.StateListed {
		t.Fatalf("observed state = %q, want %q", worked.ObservedState, effect.StateListed)
	}
	if len(commands.calls) != 1 {
		t.Fatalf("commands = %+v, want the single listing command", commands.calls)
	}
	if commands.calls[0].path != entry.SudoPath || commands.calls[0].commandLine() != "/usr/bin/sudo -n -l" {
		t.Fatalf("the read ran %q, want %s", commands.calls[0].commandLine(), "/usr/bin/sudo -n -l")
	}
	want := []string{
		"/usr/bin/systemctl start odh-datanode-*.service",
		"/usr/bin/systemctl restart odh-namenode-nn1.service",
	}
	if strings.Join(worked.EffectivePrivileges, "\n") != strings.Join(want, "\n") {
		t.Fatalf("effective privileges = %+v, want %+v", worked.EffectivePrivileges, want)
	}
}

func TestAPrincipalWithoutSudoIsReportedRatherThanFailed(t *testing.T) {
	refusals := []string{
		"sudo: a password is required",
		"sudo: odh-agent is not in the sudoers file.",
		"sudo: Sorry, user odh-agent may not run sudo on node-a.",
	}
	for _, message := range refusals {
		commands := &recorder{fail: map[string]error{entry.SudoPath + " -n -l": errors.New(message)}}
		executor := agentclient.Executor{Run: commands.run}

		worked := executor.Execute(context.Background(), &agentv1.Effect{Kind: effect.KindPrivilegeList}, effect.ProbeEffectivePrivileges)
		if worked.RefusalKind != "" {
			t.Fatalf("%q refused the read with %+v, want a report", message, worked)
		}
		if worked.ObservedState != effect.StateNoEffectivePrivileges {
			t.Fatalf("%q observed %q, want %q", message, worked.ObservedState, effect.StateNoEffectivePrivileges)
		}
		if len(worked.EffectivePrivileges) != 0 {
			t.Fatalf("%q reported privileges %+v, want none", message, worked.EffectivePrivileges)
		}
	}
}

func TestAListingThatCannotBeReadIsNeverCoverage(t *testing.T) {
	commands := &recorder{answer: map[string]string{
		entry.SudoPath + " -n -l": "User odh-agent may run the following commands on node-a:\n    (root NOPASSWD: /usr/bin/systemctl start odh-datanode-*.service\n",
	}}
	executor := agentclient.Executor{Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{Kind: effect.KindPrivilegeList}, effect.ProbeEffectivePrivileges)
	if worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want the unreadable listing to be reported", worked)
	}
	if worked.ObservedState != effect.StateListingUnreadable {
		t.Fatalf("observed state = %q, want %q", worked.ObservedState, effect.StateListingUnreadable)
	}
	if len(worked.EffectivePrivileges) != 0 {
		t.Fatalf("effective privileges = %+v, want none", worked.EffectivePrivileges)
	}
}

func TestAFailedReadIsACommandFailureAndNotAReport(t *testing.T) {
	commands := &recorder{fail: map[string]error{entry.SudoPath + " -n -l": errors.New("exec: \"/usr/bin/sudo\": no such file or directory")}}
	executor := agentclient.Executor{Run: commands.run}

	worked := executor.Execute(context.Background(), &agentv1.Effect{Kind: effect.KindPrivilegeList}, effect.ProbeEffectivePrivileges)
	if worked.RefusalKind != effect.RefusalCommandFailed {
		t.Fatalf("worked = %+v, want command_failed", worked)
	}
}

func TestTheEffectivePrivilegesReadCarriesNoUnitAndNoTarget(t *testing.T) {
	refused := []*agentv1.Effect{
		{Kind: effect.KindPrivilegeList, Unit: "odh-namenode-nn1.service"},
		{Kind: effect.KindPrivilegeList, Target: "patroni"},
	}
	for _, work := range refused {
		commands := &recorder{}
		executor := agentclient.Executor{Run: commands.run}
		worked := executor.Execute(context.Background(), work, effect.ProbeEffectivePrivileges)
		if worked.RefusalKind != effect.RefusalPolicyRefused {
			t.Fatalf("worked = %+v, want policy_refused", worked)
		}
		if len(commands.calls) != 0 {
			t.Fatalf("commands = %+v, want no execution", commands.calls)
		}
	}

	commands := &recorder{}
	executor := agentclient.Executor{Run: commands.run}
	if worked := executor.Execute(context.Background(), &agentv1.Effect{Kind: effect.KindPrivilegeList}, effect.ProbeUnitActive); worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want the read to refuse another probe", worked)
	}
}
