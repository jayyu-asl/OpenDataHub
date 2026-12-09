package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

const (
	germanDenial             = "sudo: Ein Passwort ist notwendig\n"
	roleManifestPath         = "../../contracts/roles/starter-set.json"
	roleSchemaPath           = "../../contracts/roles/role-manifest.schema.json"
	distributionManifestPath = "../../contracts/distribution/distribution-manifest.json"
	distributionSchemaPath   = "../../contracts/distribution/distribution-manifest.schema.json"
)

type installRoute struct {
	attempt  sshroute.Result
	probe    sshroute.Result
	probeErr error
	listing  string
	asked    [][]string
}

func (r *installRoute) Run(_ context.Context, argv []string, _ []byte) (sshroute.Result, error) {
	r.asked = append(r.asked, argv)
	switch {
	case len(argv) == 3 && argv[2] == "--list":
		return sshroute.Result{Stdout: r.listing}, nil
	case len(argv) > 3 && argv[2] == "-l" && argv[3] == "--":
		return r.probe, r.probeErr
	case argv[0] == rpmPath:
		return sshroute.Result{ExitCode: 1}, nil
	}
	return r.attempt, nil
}

func (r *installRoute) Close() error { return nil }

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

func TestALocalizedDenialOnTheOfflineInstallIsClassifiedByTheProbeAndNotBySudosText(t *testing.T) {
	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	pinned, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	list, declared := emitted.List(rolemanifest.Manager)
	if !declared {
		t.Fatal("the emitted lists carry no manager's list")
	}

	host := inventory.Host{DNSName: "node-a", IntendedRoles: []inventory.IntendedRole{{Role: "namenode", Instance: "nn1"}}}
	packages := declaredPackages(manifest, host.IntendedRoles)
	command := entry.Entry{
		Command: entry.DnfPath,
		Arguments: append([]string{
			"-y", disablerepoAll, enablerepo + manifest.OfflineRepository, installVerb,
		}, packages...),
	}
	if !list.Admits(command.Text()) {
		t.Fatalf("the manager's list does not admit %q", command.Text())
	}
	listing := "User odh-manager may run the following commands on node-a:\n    (root) NOPASSWD: " + command.Text() + "\n"

	cases := []struct {
		name     string
		probe    sshroute.Result
		probeErr error
		want     string
	}{
		{name: "the probe is refused", probe: sshroute.Result{ExitCode: 1}, want: effect.RefusalPolicyRefused},
		{name: "the probe permits the entry", probe: sshroute.Result{ExitCode: 0}, want: effect.RefusalCommandFailed},
		{name: "the probe cannot answer", probeErr: errors.New("sshroute: the remote command did not start"), want: effect.RefusalCommandFailed},
	}
	for _, item := range cases {
		route := &installRoute{
			attempt:  sshroute.Result{ExitCode: 1, Stderr: germanDenial},
			probe:    item.probe,
			probeErr: item.probeErr,
			listing:  listing,
		}
		session := &session{service: &Service{manifest: manifest, list: list}, Runner: steprun.Runner{Route: route, List: list}, host: host}

		refusal := session.packages(context.Background())
		if refusal.RefusalKind != item.want {
			t.Fatalf("%s: refusal kind = %q, want %q", item.name, refusal.RefusalKind, item.want)
		}
		if item.want != effect.RefusalPolicyRefused {
			continue
		}
		if refusal.Command != command.Text() || refusal.MissingList != list.Account {
			t.Fatalf("%s: refusal names %q and list %q, want the attempted entry and the list it belongs to", item.name, refusal.Command, refusal.MissingList)
		}
		if len(refusal.Missing) != 1 || refusal.Missing[0] != command.Text() {
			t.Fatalf("%s: missing = %+v, want the attempted entry", item.name, refusal.Missing)
		}
		probes := 0
		for _, argv := range route.asked {
			if len(argv) > 3 && argv[2] == "-l" && argv[3] == "--" {
				probes++
				if got := strings.Join(argv, " "); got != "/usr/bin/sudo -n -l -- "+command.Text() {
					t.Fatalf("%s: the probe = %q", item.name, got)
				}
			}
		}
		if probes != 1 {
			t.Fatalf("%s: probes = %d, want exactly one", item.name, probes)
		}
	}
}
