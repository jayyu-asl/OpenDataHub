package t0_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	privaImage = "odh-t0-priva"

	privaRole     = "namenode"
	privaInstance = "nn1"
)

func t0RolePreparationPath(hostID string) string {
	return "/api/v1/clusters/" + t0Cluster + "/hosts/" + hostID + "/role-preparation"
}

func t0RolePreparationExecutionPath(hostID string) string {
	return t0RolePreparationPath(hostID) + "/execution"
}

func t0PrepareHost(t *testing.T, f *fixture, intended ...inventory.IntendedRole) inventory.Host {
	t.Helper()

	ctx := context.Background()
	if _, err := f.inventory.CreateCluster(ctx, f.administrator(), t0Cluster); err != nil {
		t.Fatalf("create the cluster: %v", err)
	}
	host, err := f.inventory.CreateHost(ctx, f.administrator(), t0Cluster, t0HostName, t0Fingerprint, intended)
	if err != nil {
		t.Fatalf("create the host: %v", err)
	}
	return host
}

func t0SubmitRolePreparation(t *testing.T, f *fixture, token string, hostID string, key string) []string {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodPost, t0RolePreparationPath(hostID), map[string]any{"idempotency_key": key}, bearerHeader(token))
	if status != http.StatusCreated {
		t.Fatalf("submit the role preparation = %d (%s)", status, body)
	}
	var submitted struct {
		Operations []struct {
			ID string `json:"operation_id"`
		} `json:"operations"`
	}
	if err := json.Unmarshal([]byte(body), &submitted); err != nil {
		t.Fatalf("decode the submission %q: %v", body, err)
	}
	if len(submitted.Operations) == 0 {
		t.Fatalf("the submission carries no operation: %s", body)
	}
	identifiers := make([]string, 0, len(submitted.Operations))
	for _, operation := range submitted.Operations {
		identifiers = append(identifiers, operation.ID)
	}
	return identifiers
}

func t0RunRolePreparation(t *testing.T, f *fixture, token string, hostID string, operationID string) roleprep.RunReport {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodPost, t0RolePreparationExecutionPath(hostID), map[string]any{"operation_id": operationID}, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("run the role preparation = %d (%s)", status, body)
	}
	var report roleprep.RunReport
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("decode the run report %q: %v", body, err)
	}
	return report
}

func runPRIVA(t *testing.T) {
	clearRecord(t, t0CasePRIVA)

	emitted, manifest, managersList, agentsList := t0Emitted(t)
	accountA := manifest.Accounts[rolemanifest.Manager].Name
	accountB := manifest.Accounts[rolemanifest.Agent].Name
	image := containertest.Build(t, privaImage, t0SudoImage(containertest.Base(t), accountA), nil)

	instance, declared := manifest.RoleInstance(privaRole, privaInstance)
	if !declared {
		t.Fatalf("the role manifest declares no %s/%s", privaRole, privaInstance)
	}
	family := declaredFamily(t, manifest, instance)
	removed := entry.Entry{
		Command: entry.UseraddPath,
		Arguments: []string{
			"--system", "--no-create-home", "--gid", family.Group,
			"--home-dir", manifest.Roots.Home + "/" + family.Account,
			"--shell", entry.NologinShell, family.Account,
		},
	}.Text()

	observed := make([]string, 0, 12)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		engine := string(db.Engine())
		container := startT0Container(t, image, accountA)
		installSudoers(t, container, managersList.Account, managersList.Sudoers)
		installSudoers(t, container, agentsList.Account, agentsList.Sudoers)
		if stdout, stderr, code := rootOf(t, container, "visudo", "-c"); code != 0 {
			t.Fatalf("visudo refused the emitted lists: %d (%s%s)", code, stdout, stderr)
		}
		if installed := sudoersOf(t, container, accountB); installed != agentsList.Sudoers {
			t.Fatalf("the installed list of %s is not the agent's list", accountB)
		}

		key := writeT0PrincipalKey(t)
		f := newFixture(t, db, "", withServices(func(t *testing.T, parts fixtureParts) (app.Dependencies, error) {
			service, err := roleprep.New(roleprep.Options{
				DB:         parts.DB,
				Epoch:      parts.Epoch,
				Inventory:  parts.Inventory,
				Attempts:   parts.Attempts,
				Operations: parts.Operations,
				Manifest:   manifest,
				Emitted:    emitted,
				Dial:       container.dialer(),
				SSHKeyPath: key,
			})
			if err != nil {
				return app.Dependencies{}, err
			}
			return app.Dependencies{RolePrep: service}, nil
		}))
		f.take(t)
		f.bootstrap(t)
		token := f.createToken(t, f.client, f.signIn(t, f.client, t0Actor, t0Password))
		host := t0PrepareHost(t, f, inventory.IntendedRole{Role: privaRole, Instance: privaInstance})

		report := t0RunRolePreparation(t, f, token, host.HostID, t0SubmitRolePreparation(t, f, token, host.HostID, "priv-a")[0])
		if report.State != operation.StateCompleted || report.Refused != "" || len(report.Steps) != 3 {
			t.Fatalf("the role preparation of the admitted host = %+v", report)
		}
		for _, step := range report.Steps {
			if step.Outcome != effect.OutcomeObserved {
				t.Fatalf("the step %s of the admitted host = %+v", step.Step, step)
			}
		}

		home := manifest.Roots.Home + "/" + family.Account
		if container.AccountOf(family.Account) == "" {
			t.Fatalf("the admitted account %s was not created in the container", family.Account)
		}
		if state := stateOf(t, container, home); state != privilege.DirectoryState(privilege.HomePlacement(family.Account, family.Group)) {
			t.Fatalf("the home %s is %q, want the declared owner, group and mode", home, state)
		}
		for _, directory := range instance.Directories {
			if state := stateOf(t, container, directory.Path); state != privilege.DirectoryState(privilege.DirectoryPlacementOf(directory.Kind, family.Account, family.Group)) {
				t.Fatalf("the declared directory %s is %q, want the declared owner, group and mode", directory.Path, state)
			}
		}

		commands := container.privileged()
		if len(commands) < 5 {
			t.Fatalf("the container ran %v, want the listing and the admitted installation effects", commands)
		}
		if commands[0] != entry.SudoPath+" "+entry.NonInteractive+" --list" {
			t.Fatalf("the first privileged command was %q, want the read of the effective privileges", commands[0])
		}
		reads := 0
		for _, command := range commands {
			if command == t0PrivilegedPrefix+"--list" {
				reads++
			}
		}
		if reads < len(report.Steps) {
			t.Fatalf("the container read the effective privileges %d times, want one before every step", reads)
		}
		for _, command := range commands[1:] {
			text := strings.TrimPrefix(command, t0PrivilegedPrefix)
			if text == "--list" {
				continue
			}
			if !managersList.Admits(text) {
				t.Fatalf("the container ran %q, which the manager's list does not admit", text)
			}
		}
		for _, target := range container.addressedTargets() {
			if target.User != accountA || target.Fingerprint != t0Fingerprint || target.DNSName != t0HostName {
				t.Fatalf("the Manager addressed %+v, want the manager's account and the pinned fingerprint", target)
			}
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "intent_completed"); n != 3 {
			t.Fatalf("completed intents = %d, want one per step", n)
		}

		agentOnlyText := entry.Systemctl("restart", instance.Unit).Text()
		unapprovedEntry := entry.Entry{
			Command:   entry.InstallPath,
			Arguments: []string{"-m", "0644", "/etc/hostname", "/etc/systemd/system/odh-unapproved.service"},
		}
		for _, negative := range []struct {
			name      string
			argv      []string
			text      string
			admittedB bool
		}{
			{name: "an Agent-only action", argv: entry.Systemctl("restart", instance.Unit).SudoArgv(), text: agentOnlyText, admittedB: true},
			{name: "an unapproved action", argv: unapprovedEntry.SudoArgv(), text: unapprovedEntry.Text()},
		} {
			if managersList.Admits(negative.text) {
				t.Fatalf("%s is admitted by the manager's list: %q", negative.name, negative.text)
			}
			if negative.admittedB && !agentsList.Admits(negative.text) {
				t.Fatalf("%s is not the Agent-only shape the case names: %q", negative.name, negative.text)
			}
			result, err := container.Run(ctx, negative.argv, nil)
			if err != nil {
				t.Fatalf("carry %s to the container: %v", negative.name, err)
			}
			if result.ExitCode == 0 || !t0SudoDenied(result.Stderr) {
				t.Fatalf("%s ran as %s with exit %d (%s)", negative.name, accountA, result.ExitCode, result.Stderr)
			}
		}
		if present(t, container, "/etc/systemd/system/odh-unapproved.service") {
			t.Fatal("a refused action wrote a unit file into the protected directory")
		}

		before := len(container.privileged())
		installSudoers(t, container, managersList.Account, withoutLine(managersList.Sudoers, removed))
		refused := t0RunRolePreparation(t, f, token, host.HostID, t0SubmitRolePreparation(t, f, token, host.HostID, "priv-a-removed")[0])
		if refused.Refused != roleprep.ReasonPrivilegesMissing || len(refused.Steps) != 1 {
			t.Fatalf("the preparation with a removed entry = %+v", refused)
		}
		if len(refused.Steps[0].MissingPrivileges) != 1 || refused.Steps[0].MissingPrivileges[0] != removed {
			t.Fatalf("the refusal names %v, want the exact removed line %q", refused.Steps[0].MissingPrivileges, removed)
		}
		if refused.Steps[0].RefusalKind != effect.RefusalPolicyRefused {
			t.Fatalf("the refusal kind = %q, want a policy refusal", refused.Steps[0].RefusalKind)
		}
		if after := len(container.privileged()); after != before+1 {
			t.Fatalf("the refused preparation ran %d privileged commands, want only the read of the effective privileges", after-before)
		}
		if sudoersOf(t, container, managersList.Account) != withoutLine(managersList.Sudoers, removed) {
			t.Fatal("the container's installed list changed while the preparation was refused")
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "intent_failed"); n != 1 {
			t.Fatalf("failed intents = %d, want the single refused preparation", n)
		}
		container.assertCarried(t)

		observed = append(observed,
			engine+": in a container with real sudo and visudo the emitted manager's and agent's lists parsed, and the Manager addressed "+t0HostName+" as "+accountA+" with the pinned fingerprint",
			engine+": the admitted installation entries of the manager's list created the "+family.Account+" account, its home "+home+" and the literal configuration and log directories of the role with their declared owner, group and mode, and every privileged command was admitted by the emitted list",
			engine+": as "+accountA+" an Agent-only unit control and an unapproved install were both refused by sudo, and no unit file appeared in the protected directory",
			engine+": removing the line for "+removed+" from the installed manager's list refused the preparation before the first change, named that exact line, and ran no privileged command but the read",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CasePRIVA,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI, one management database process per engine and one container with real sudo and visudo carrying the emitted lists; container sudo behaviour is not the admitted operating system's behaviour",
		FaultClass:         faultNone,
		Engines:            "postgres, mysql",
		WhatItProves:       "Executed as the manager account in a container with real sudo, the admitted manager's list installation entries create the role account, its home and the declared role paths with their declared owner, group and mode, an Agent-only action and an unapproved action are refused by the host's own sudo with no protected state written, and a removed entry refuses the preparation before the first change and names the exact line to add.",
		WhatItDoesNotProve: "The admitted operating system's sudo policy or any accepted-estate result: the container's sudo build, defaults and listpw behaviour are not those of an admitted EL8 or EL9 host, no unit action is executed because the container has no systemd as init, and the route that carries the Manager's commands is a stand-in for the verified SSH route.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/PRIV-A ./tests/t0",
		Observed:           observed,
	})
}
