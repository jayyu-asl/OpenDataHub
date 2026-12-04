package t0_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	acctImage = "odh-t0-acct:1"
	acctMount = "/mnt/odh-data"

	acctRole     = "namenode"
	acctInstance = "nn1"
	acctOther    = "zookeeper-voter"
	acctOtherID  = "zk1"
)

func t0RolePreparationOperations(t *testing.T, f *fixture, token string, hostID string, key string) map[string]string {
	t.Helper()

	byRef := map[string]string{}
	for _, id := range t0SubmitRolePreparation(t, f, token, hostID, key) {
		status, body := f.do(t, f.client, http.MethodGet, "/api/v1/clusters/"+t0Cluster+"/operations/"+id, nil, bearerHeader(token))
		if status != http.StatusOK {
			t.Fatalf("read the submitted operation = %d (%s)", status, body)
		}
		var detail struct {
			Plan struct {
				Steps []struct {
					Targets []struct {
						Ref string `json:"ref"`
					} `json:"targets"`
				} `json:"steps"`
			} `json:"plan"`
		}
		if err := json.Unmarshal([]byte(body), &detail); err != nil {
			t.Fatalf("decode the submitted operation %q: %v", body, err)
		}
		if len(detail.Plan.Steps) == 0 || len(detail.Plan.Steps[0].Targets) != 1 {
			t.Fatalf("the submitted operation carries %s", body)
		}
		byRef[detail.Plan.Steps[0].Targets[0].Ref] = id
	}
	return byRef
}

func t0Refused(t *testing.T, report roleprep.RunReport, reason string) roleprep.StepReport {
	t.Helper()

	if report.Refused != reason || len(report.Steps) == 0 {
		t.Fatalf("the preparation = %+v, want a refusal with %s", report, reason)
	}
	step := report.Steps[len(report.Steps)-1]
	if step.Reason != reason {
		t.Fatalf("the refused step = %+v, want the reason %s", step, reason)
	}
	return step
}

func t0Confirmed(t *testing.T, f *fixture, token string, hostID string, role string, instance string, path string) roleprep.DataPath {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodPut, "/api/v1/clusters/"+t0Cluster+"/hosts/"+hostID+"/role-data-paths", map[string]any{
		"role":     role,
		"instance": instance,
		"path":     path,
	}, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("confirm the role data path = %d (%s)", status, body)
	}
	var confirmed roleprep.DataPath
	if err := json.Unmarshal([]byte(body), &confirmed); err != nil {
		t.Fatalf("decode the confirmed data path %q: %v", body, err)
	}
	return confirmed
}

func runACCT(t *testing.T) {
	clearRecord(t, t0CaseACCT)

	emitted, manifest, listA, listB := t0Emitted(t)
	accountA := manifest.Principals[privilege.PrincipalA].Account
	buildT0Image(t, acctImage, t0SudoImage(accountA), nil)

	primary, declared := manifest.RoleInstance(acctRole, acctInstance)
	if !declared {
		t.Fatalf("the role manifest declares no %s/%s", acctRole, acctInstance)
	}
	other, declared := manifest.RoleInstance(acctOther, acctOtherID)
	if !declared {
		t.Fatalf("the role manifest declares no %s/%s", acctOther, acctOtherID)
	}
	primaryFamily := manifest.Families[0]
	otherFamily := manifest.Families[1]
	primaryID := manifest.InstanceID(t0Cluster, primary)
	otherID := manifest.InstanceID(t0Cluster, other)
	primaryRef := acctRole + "/" + t0HostName + "/" + primaryID
	otherRef := acctOther + "/" + t0HostName + "/" + otherID
	primaryHome := manifest.Roots.Home + "/" + primaryFamily.Account
	otherHome := manifest.Roots.Home + "/" + otherFamily.Account
	dataPath := acctMount + "/odh/" + otherID

	observed := make([]string, 0, 12)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		engine := string(db.Engine())
		media := t0MediaDirectory(t, acctImage)
		container := startT0Container(t, acctImage, accountA, "--cap-add", "SYS_ADMIN", "-v", media+":"+acctMount)
		container.installSudoers(listA.Account, listA.Sudoers)
		container.installSudoers(listB.Account, listB.Sudoers)
		if stdout, stderr, code := container.root("visudo", "-c"); code != 0 {
			t.Fatalf("visudo refused the emitted lists: %d (%s%s)", code, stdout, stderr)
		}
		if _, _, code := container.root("install", "-d", "-m", "0755", dataPath); code != 0 {
			t.Fatalf("prepare the role data path %s: %d", dataPath, code)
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
				Dial:       container.rolePreparationDialer(),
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
		host := t0PrepareHost(t, f,
			inventory.IntendedRole{Role: acctRole, Instance: acctInstance},
			inventory.IntendedRole{Role: acctOther, Instance: acctOtherID},
		)

		operations := t0RolePreparationOperations(t, f, token, host.HostID, "acct-base")
		if len(operations) != 2 {
			t.Fatalf("the submission carries %v, want one operation per placed role instance", operations)
		}
		report := t0RunRolePreparation(t, f, token, host.HostID, operations[primaryRef])
		if report.State != operation.StateCompleted || report.Refused != "" {
			t.Fatalf("the first preparation of %s = %+v", primaryRef, report)
		}
		if container.accountOf(primaryFamily.Account) == "" {
			t.Fatalf("the account %s was not created", primaryFamily.Account)
		}
		if state := container.state(primaryHome); state != privilege.DirectoryState(privilege.HomePlacement(primaryFamily.Account, primaryFamily.Group)) {
			t.Fatalf("the home %s is %q, want the declared owner, group and mode", primaryHome, state)
		}
		if report := t0RunRolePreparation(t, f, token, host.HostID, operations[otherRef]); report.State != operation.StateCompleted {
			t.Fatalf("the first preparation of %s = %+v", otherRef, report)
		}
		if container.present(otherHome) {
			t.Fatalf("a home was created for %s, whose family declares none", otherFamily.Account)
		}

		before := len(container.privileged())
		operations = t0RolePreparationOperations(t, f, token, host.HostID, "acct-existing")
		report = t0RunRolePreparation(t, f, token, host.HostID, operations[primaryRef])
		if report.State != operation.StateCompleted {
			t.Fatalf("the preparation of an existing account = %+v", report)
		}
		if after := len(container.privileged()); after != before+1 {
			t.Fatalf("reusing the existing account ran %d privileged commands, want only the read of the effective privileges", after-before)
		}

		state, declared := manifest.Roots.Get(privilege.RootState)
		if !declared {
			t.Fatal("the role manifest declares no state root")
		}
		owned := state + "/" + primaryID
		if _, _, code := container.root("chown", "root:root", owned); code != 0 {
			t.Fatalf("prepare the previously owned path %s: %d", owned, code)
		}
		if _, _, code := container.root("chmod", "0700", owned); code != 0 {
			t.Fatalf("prepare the previously owned path %s: %d", owned, code)
		}
		before = len(container.privileged())
		operations = t0RolePreparationOperations(t, f, token, host.HostID, "acct-path")
		t0Refused(t, t0RunRolePreparation(t, f, token, host.HostID, operations[primaryRef]), roleprep.ReasonPathConflict)
		if after := len(container.privileged()); after != before+1 {
			t.Fatalf("a path conflict ran %d privileged commands, want no repair", after-before)
		}
		if container.state(owned) != "root:root:700" {
			t.Fatalf("the previously owned path %s is %q, want it left untouched", owned, container.state(owned))
		}

		if _, _, code := container.root("rm", "-rf", primaryHome); code != 0 {
			t.Fatalf("remove the home %s: %d", primaryHome, code)
		}
		before = len(container.privileged())
		operations = t0RolePreparationOperations(t, f, token, host.HostID, "acct-home")
		t0Refused(t, t0RunRolePreparation(t, f, token, host.HostID, operations[primaryRef]), roleprep.ReasonHomeAbsent)
		if after := len(container.privileged()); after != before+1 {
			t.Fatalf("a missing home ran %d privileged commands, want no repair", after-before)
		}
		if container.present(primaryHome) {
			t.Fatalf("the missing home %s was repaired", primaryHome)
		}

		identifier := strings.Split(container.accountOf(primaryFamily.Account), ":")[2]
		if _, _, code := container.root("useradd", "--system", "--non-unique", "--uid", identifier, "--shell", "/sbin/nologin", "odh-foreign"); code != 0 {
			t.Fatalf("prepare the UID conflict: %d", code)
		}
		operations = t0RolePreparationOperations(t, f, token, host.HostID, "acct-uid")
		t0Refused(t, t0RunRolePreparation(t, f, token, host.HostID, operations[primaryRef]), roleprep.ReasonUIDConflict)
		if _, _, code := container.root("userdel", "odh-foreign"); code != 0 {
			t.Fatalf("withdraw the UID conflict: %d", code)
		}

		groupRecord, _, _ := container.root("getent", "group", primaryFamily.Group)
		group := strings.Split(strings.TrimSpace(groupRecord), ":")[2]
		if _, _, code := container.root("groupadd", "--system", "--non-unique", "--gid", group, "odh-yarn"); code != 0 {
			t.Fatalf("prepare the GID conflict: %d", code)
		}
		operations = t0RolePreparationOperations(t, f, token, host.HostID, "acct-gid")
		t0Refused(t, t0RunRolePreparation(t, f, token, host.HostID, operations[primaryRef]), roleprep.ReasonGIDConflict)

		operations = t0RolePreparationOperations(t, f, token, host.HostID, "acct-independent")
		if report := t0RunRolePreparation(t, f, token, host.HostID, operations[otherRef]); report.State != operation.StateCompleted {
			t.Fatalf("the independent role instance = %+v, want it unaffected by the refused role", report)
		}

		status, body := f.do(t, f.client, http.MethodGet, "/api/v1/clusters/"+t0Cluster+"/hosts/"+host.HostID+"/role-data-paths/proposals", nil, bearerHeader(token))
		if status != http.StatusOK {
			t.Fatalf("read the role data path proposals = %d (%s)", status, body)
		}
		var proposals roleprep.ProposalReport
		if err := json.Unmarshal([]byte(body), &proposals); err != nil {
			t.Fatalf("decode the proposals %q: %v", body, err)
		}
		offered := false
		for _, mount := range proposals.Mounts {
			if mount.Target == acctMount {
				offered = true
			}
		}
		if !offered {
			t.Fatalf("the proposals carry %v, want the mount the host actually has", proposals.Mounts)
		}

		confirmed := t0Confirmed(t, f, token, host.HostID, acctOther, acctOtherID, dataPath)
		if confirmed.MountPoint != acctMount || confirmed.SystemDisk {
			t.Fatalf("the confirmed data path = %+v, want the declared mount", confirmed)
		}
		operations = t0RolePreparationOperations(t, f, token, host.HostID, "acct-mounted")
		if report := t0RunRolePreparation(t, f, token, host.HostID, operations[otherRef]); report.State != operation.StateCompleted {
			t.Fatalf("the preparation with a confirmed data path = %+v", report)
		}

		if _, _, code := container.root("rm", "-rf", dataPath); code != 0 {
			t.Fatalf("remove the data path %s: %d", dataPath, code)
		}
		before = len(container.privileged())
		operations = t0RolePreparationOperations(t, f, token, host.HostID, "acct-data-path")
		t0Refused(t, t0RunRolePreparation(t, f, token, host.HostID, operations[otherRef]), roleprep.ReasonDataPathAbsent)
		if after := len(container.privileged()); after != before+1 {
			t.Fatalf("an absent data path ran %d privileged commands, want no repair", after-before)
		}
		if container.present(dataPath) {
			t.Fatalf("the platform created the data path %s it does not own", dataPath)
		}

		if _, _, code := container.root("umount", acctMount); code != 0 {
			t.Fatalf("drop the mount %s: %d", acctMount, code)
		}
		if _, _, code := container.root("install", "-d", "-m", "0755", dataPath); code != 0 {
			t.Fatalf("keep the pathname %s present: %d", dataPath, code)
		}
		before = len(container.privileged())
		operations = t0RolePreparationOperations(t, f, token, host.HostID, "acct-mount-dropped")
		step := t0Refused(t, t0RunRolePreparation(t, f, token, host.HostID, operations[otherRef]), roleprep.ReasonMountAbsent)
		if step.RefusalKind != effect.RefusalWrongTargetState {
			t.Fatalf("the dropped mount = %+v, want a wrong target state", step)
		}
		if after := len(container.privileged()); after != before+1 {
			t.Fatalf("a dropped mount ran %d privileged commands, want no repair", after-before)
		}
		if !container.present(dataPath) {
			t.Fatalf("the pathname %s was removed by a refused preparation", dataPath)
		}
		container.assertCarried(t)

		observed = append(observed,
			engine+": as "+accountA+" in a container with real sudo the admitted List A entries created the "+primaryFamily.Account+" account, its home "+primaryHome+" and the declared role paths, and created no home for "+otherFamily.Account+", whose family declares none",
			engine+": an existing account was reused untouched with no privileged command but the read, a previously owned path was refused with "+roleprep.ReasonPathConflict+" and left as it was, and a missing required home was reported as "+roleprep.ReasonHomeAbsent+" and never repaired",
			engine+": a UID held by another account was refused with "+roleprep.ReasonUIDConflict+" and a GID held by another declared group with "+roleprep.ReasonGIDConflict+", while the independent role instance on the same host completed",
			engine+": the data path confirmed on the mount the host actually has was verified before any change, a mount dropped after enrollment refused only the dependent role with "+roleprep.ReasonMountAbsent+" while the pathname stayed present, and a removed data path was refused with "+roleprep.ReasonDataPathAbsent+" without the platform creating it",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CaseACCT,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI, one management database process per engine and one container with real sudo, a bind-mounted data directory and CAP_SYS_ADMIN so that a mount can be dropped; container sudo behaviour is not the admitted operating system's behaviour and the container's mount table is not an admitted host's",
		FaultClass:         faultNone,
		Engines:            "postgres, mysql",
		WhatItProves:       "Executed as the principal A account in a container with real sudo, an account, its home and the declared role paths are created only when absent and with their declared owner, group and mode, an existing account is reused untouched, a previously owned path, a missing required home, a UID conflict and a GID conflict are reported and never repaired, the independent role instance on the same host still completes, and a confirmed role data path is verified against the mounts the host actually has, refusing only the dependent role when the mount is dropped or the path is absent.",
		WhatItDoesNotProve: "The admitted operating system's account, mount or sudo behaviour, or any accepted-estate result: the container's users, mount table and sudo build are not those of an admitted EL8 or EL9 host, no EL8 substrate is exercised here, the route that carries the Manager's commands is a stand-in for the verified SSH route, and the container's overlay root filesystem is not a customer's data disk.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/ACCT ./tests/t0",
		Observed:           observed,
	})
}
