package delivery

import (
	"context"
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

const (
	roleManifestPath         = "../../contracts/roles/starter-set.json"
	roleSchemaPath           = "../../contracts/roles/role-manifest.schema.json"
	distributionManifestPath = "../../contracts/distribution/distribution-manifest.json"
	distributionSchemaPath   = "../../contracts/distribution/distribution-manifest.schema.json"
)

type scriptedTarget struct {
	answer  adapter.Result
	refusal error
	asked   [][]string
}

func (t *scriptedTarget) Run(_ context.Context, argv []string, _ []byte) (adapter.Result, error) {
	t.asked = append(t.asked, argv)
	if t.refusal != nil {
		return adapter.Result{}, t.refusal
	}
	return t.answer, nil
}

func TestTheOfflineInstallPlanCarriesTheDocumentsThePackagesAndThePayloadInOrder(t *testing.T) {
	host := inventory.Host{DNSName: "node-a"}
	plan := (&Service{}).Plan(host)

	want := []string{StepDocuments, StepPackages, StepPayload}
	if len(plan.Steps) != len(want) {
		t.Fatalf("plan = %+v, want the documents, packages and payload steps", plan.Steps)
	}
	for index, step := range plan.Steps {
		if step.Name != want[index] {
			t.Fatalf("step %d = %q, want %q", index, step.Name, want[index])
		}
		if len(step.Targets) != 1 || step.Targets[0].Ref != TargetRef(host.DNSName, want[index]) {
			t.Fatalf("step %q targets %+v, want one target on the host", step.Name, step.Targets)
		}
		if index == 0 {
			if len(step.DependsOn) != 0 {
				t.Fatalf("step %q depends on %v, want none", step.Name, step.DependsOn)
			}
			continue
		}
		if len(step.DependsOn) != 1 || step.DependsOn[0] != want[index-1] {
			t.Fatalf("step %q depends on %v, want %q", step.Name, step.DependsOn, want[index-1])
		}
	}
}

func TestThePackagesStepReportsTheAgentsRefusalAndTheFailedCommandAsTheyAre(t *testing.T) {
	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}

	host := inventory.Host{DNSName: "node-a", IntendedRoles: []inventory.IntendedRole{{Role: "namenode", Instance: "nn1"}}}
	packages := declaredPackages(manifest, host.IntendedRoles)
	install := entry.Entry{
		Command: entry.DnfPath,
		Arguments: append([]string{
			"-y", disablerepoAll, enablerepo + manifest.OfflineRepository, installVerb,
		}, packages...),
	}
	query := []string{rpmPath, queryArgument, packages[0]}

	cases := []struct {
		name    string
		target  *scriptedTarget
		refusal steprun.Result
	}{
		{
			name:    "the agent refuses the install",
			target:  &scriptedTarget{refusal: &adapter.PolicyRefusal{Command: install.Text(), List: "odh-agent"}},
			refusal: steprun.Result{RefusalKind: effect.RefusalPolicyRefused, Reason: ReasonEntryNotEmitted, Command: install.Text(), MissingList: "odh-agent"},
		},
		{
			name:    "the agent cannot answer",
			target:  &scriptedTarget{refusal: errors.New("agentcommand: command_unanswered")},
			refusal: steprun.Result{RefusalKind: effect.RefusalCommandFailed, Reason: ReasonCommandFailed},
		},
	}
	for _, item := range cases {
		item.target.answer = adapter.Result{ExitCode: 1}
		step := &session{service: &Service{manifest: manifest}, target: item.target, host: host}

		refusal := step.packages(context.Background())
		if refusal.RefusalKind != item.refusal.RefusalKind || refusal.Reason != item.refusal.Reason {
			t.Fatalf("%s: refusal = %+v, want %+v", item.name, refusal, item.refusal)
		}
		if refusal.Command != item.refusal.Command || refusal.MissingList != item.refusal.MissingList {
			t.Fatalf("%s: refusal names %q and list %q, want %q and %q", item.name, refusal.Command, refusal.MissingList, item.refusal.Command, item.refusal.MissingList)
		}
		if !refusal.Stop {
			t.Fatalf("%s: refusal does not stop the run", item.name)
		}
		if len(item.target.asked) != 1 || !sameArgv(item.target.asked[0], query) {
			t.Fatalf("%s: the target ran %v, want the one package query before anything else", item.name, item.target.asked)
		}
	}

	packages_ := &packageTarget{}
	step := &session{service: &Service{manifest: manifest}, target: packages_, host: host}
	if result := step.packages(context.Background()); result.Outcome != effect.OutcomeObserved {
		t.Fatalf("the packages step = %+v, want it observed once the agent answers", result)
	}
	runs := packages_.asked
	if len(runs) != 3 {
		t.Fatalf("the target ran %v, want the query, the install and the query again", runs)
	}
	if !sameArgv(runs[1], install.Argv()) || !sameArgv(runs[2], query) {
		t.Fatalf("the target ran %v, want the plain install entry through the agent and the query after it", runs)
	}

	failingStep := &session{service: &Service{manifest: manifest}, target: &failingInstall{install: install.Argv()}, host: host}
	if result := failingStep.packages(context.Background()); result.RefusalKind != effect.RefusalCommandFailed || result.Reason != ReasonCommandFailed {
		t.Fatalf("a failed install entry = %+v, want the command failure", result)
	}
}

type packageTarget struct {
	installed bool
	asked     [][]string
}

func (p *packageTarget) Run(_ context.Context, argv []string, _ []byte) (adapter.Result, error) {
	p.asked = append(p.asked, argv)
	if len(argv) == 3 && argv[1] == queryArgument {
		if p.installed {
			return adapter.Result{ExitCode: 0, Stdout: argv[2] + "-3.5.0-1.x86_64\n"}, nil
		}
		return adapter.Result{ExitCode: 1}, nil
	}
	p.installed = true
	return adapter.Result{ExitCode: 0}, nil
}

type failingInstall struct {
	install []string
}

func (f *failingInstall) Run(_ context.Context, argv []string, _ []byte) (adapter.Result, error) {
	if sameArgv(argv, f.install) {
		return adapter.Result{ExitCode: 4, Stderr: "Error: nothing to do\n"}, nil
	}
	return adapter.Result{ExitCode: 1}, nil
}

func sameArgv(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range want {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func TestALocalizedDenialIsNotReadAsTheManagersVerdict(t *testing.T) {
	step := &session{}
	if reason := step.refusalOf(errors.New("sudo: Ein Passwort ist notwendig")).Reason; reason != ReasonCommandFailed {
		t.Fatalf("reason = %q, want the command failure rather than a reading of sudo's text", reason)
	}
}

type commandRecorder struct {
	operations []string
}

func (r *commandRecorder) Run(_ context.Context, request agentcommand.Request) (adapter.Result, error) {
	r.operations = append(r.operations, request.Operation)
	return adapter.Result{}, nil
}

func TestEachTransitionRequestAndEachCommandInItCarriesItsOwnNumber(t *testing.T) {
	commands := &commandRecorder{}
	service := &Service{target: func(_ inventory.Host, label string, _ api.Principal, _ string) adapter.Target {
		return agenttarget.New(agenttarget.Options{
			Commands:  commands,
			Scope:     "cluster-a",
			Hostname:  "node-a",
			Operation: label,
			Actor:     "operator",
		})
	}}
	host := inventory.Host{DNSName: "node-a"}
	principal := api.Principal{Identity: "operator"}

	for _, correlationID := range []string{"correlation-1", "correlation-2"} {
		target := service.transitionTarget(host, "hadoop", StateVerified, principal, correlationID)
		for range 2 {
			if _, err := target.Run(context.Background(), []string{"/usr/bin/cat", "/etc/hadoop/namenode/conf/hdfs-site.xml"}, nil); err != nil {
				t.Fatalf("run = %v", err)
			}
		}
	}

	want := []string{
		"bundle/hadoop/verified/1/1",
		"bundle/hadoop/verified/1/2",
		"bundle/hadoop/verified/2/1",
		"bundle/hadoop/verified/2/2",
	}
	if len(commands.operations) != len(want) {
		t.Fatalf("operations = %v, want %v", commands.operations, want)
	}
	for index, operation := range want {
		if commands.operations[index] != operation {
			t.Fatalf("operation %d = %q, want %q", index, commands.operations[index], operation)
		}
	}
}
