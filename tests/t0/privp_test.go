package t0_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	preflightImage    = "odh-privilege-preflight:1"
	preflightBase     = "rockylinux:9"
	containerEngine   = "docker"
	buildNetwork      = "host"
	verifyNetwork     = "none"
	distributionPath  = "../../contracts/distribution/distribution-manifest.json"
	distributionShape = "../../contracts/distribution/distribution-manifest.schema.json"

	removedEntry = "/usr/bin/systemctl restart odh-namenode-nn1.service"
)

type sudoContainer struct {
	t       *testing.T
	image   string
	account string
	staging string
	sudoers string
}

func (c *sudoContainer) run(ctx context.Context, path string, arguments ...string) (string, string, error) {
	c.t.Helper()

	if path != entry.SudoPath || strings.Join(arguments, " ") != entry.NonInteractive+" -l" {
		c.t.Fatalf("the Agent asked for %s %s, want only the listing of its own effective privileges", path, strings.Join(arguments, " "))
	}
	if err := os.WriteFile(filepath.Join(c.staging, c.account), []byte(c.sudoers), 0o644); err != nil {
		c.t.Fatalf("stage the installed list: %v", err)
	}

	script := "install -m 0440 -o root -g root /artifacts/" + c.account + " /etc/sudoers.d/" + c.account +
		" && exec su -s /bin/sh " + c.account + " -c \"" + entry.SudoPath + " " + entry.NonInteractive + " -l\""
	command := exec.CommandContext(ctx, containerEngine, "run", "--rm", "--network", verifyNetwork,
		"-v", c.staging+":/artifacts:ro", c.image, "sh", "-c", script)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	return stdout.String(), stderr.String(), err
}

func buildSudoContainer(t *testing.T, account string) *sudoContainer {
	t.Helper()

	if !effect.Literal(account) {
		t.Fatalf("the principal account %q is not a literal token", account)
	}
	if _, err := exec.LookPath(containerEngine); err != nil {
		t.Fatalf("the privilege preflight self-check needs %s on this machine: %v", containerEngine, err)
	}

	staging := t.TempDir()
	build := filepath.Join(staging, "build")
	if err := os.MkdirAll(build, 0o755); err != nil {
		t.Fatalf("create the build context: %v", err)
	}
	dockerfile := "FROM " + preflightBase + "\nRUN dnf install -y -q sudo && dnf clean all && useradd --system --shell /sbin/nologin " + account + "\n"
	if err := os.WriteFile(filepath.Join(build, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
		t.Fatalf("write the container build context: %v", err)
	}
	output, err := exec.Command(containerEngine, "build", "--network", buildNetwork, "-t", preflightImage, build).CombinedOutput()
	if err != nil {
		t.Fatalf("the privilege preflight self-check could not build its container image: %v\n%s", err, output)
	}

	artifacts := filepath.Join(staging, "artifacts")
	if err := os.MkdirAll(artifacts, 0o755); err != nil {
		t.Fatalf("create the staging directory: %v", err)
	}
	return &sudoContainer{t: t, image: preflightImage, account: account, staging: artifacts}
}

func emittedListB(t *testing.T) (privilege.List, rolemanifest.Manifest) {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	pinned, err := distribution.Load(distributionPath, distributionShape)
	if err != nil {
		t.Fatalf("load the distribution manifest: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	for _, list := range emitted.Lists {
		if list.Principal == privilege.PrincipalB {
			return list, manifest
		}
	}
	t.Fatal("the emitted lists carry no List B")
	return privilege.List{}, manifest
}

func withoutLine(sudoers string, text string) string {
	kept := make([]string, 0)
	for _, line := range strings.Split(sudoers, "\n") {
		if strings.HasSuffix(line, ": "+text) {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func preflightOperationBody(key string, host string) map[string]any {
	return map[string]any{
		"idempotency_key": key,
		"kind":            "privilege-preflight",
		"plan": map[string]any{
			"steps": []any{map[string]any{
				"name": "read-effective-privileges",
				"targets": []any{map[string]any{
					"ref":           operation.PreflightService + "/" + host + "/" + operation.PreflightInstance,
					"desired_state": operation.PreflightDesiredState,
					"probe":         operation.ProbeEffectivePrivileges,
					"effect_class":  operation.EffectObserveFirst,
				}},
			}},
		},
	}
}

func roleOperationBody(key string, host string) map[string]any {
	return map[string]any{
		"idempotency_key": key,
		"kind":            "restart",
		"plan": map[string]any{
			"steps": []any{map[string]any{
				"name": "start",
				"targets": []any{
					map[string]any{
						"ref":           "namenode/" + host + "/nn1",
						"desired_state": "running",
						"probe":         operation.ProbeUnitActive,
						"effect_class":  operation.EffectObserveFirst,
					},
					map[string]any{
						"ref":           "datanode/" + host + "/dn7",
						"desired_state": "running",
						"probe":         operation.ProbeUnitActive,
						"effect_class":  operation.EffectObserveFirst,
					},
				},
			}},
		},
	}
}

func readEffectivePrivileges(t *testing.T, f *fixture, agent enrolledAgent, epoch int64, token string, key string, container *sudoContainer) {
	t.Helper()

	ctx := context.Background()
	status, body := f.do(t, f.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/operations", preflightOperationBody(key, t0HostName), bearerHeader(token))
	if status != http.StatusCreated {
		t.Fatalf("submit the effective privileges read = %d (%s)", status, body)
	}

	claimed, err := agent.client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agent.agentID, EpochSeen: epoch, AgentVersion: t0Version})
	if err != nil {
		t.Fatalf("claim the effective privileges read: %v", err)
	}
	if !claimed.GetHasWork() {
		t.Fatalf("the effective privileges read was not claimed: %s", claimed.GetReason())
	}
	if claimed.GetEffect().GetKind() != agentv1.EffectKind_EFFECT_KIND_PRIVILEGE_LIST || claimed.GetEffect().GetUnit() != "" {
		t.Fatalf("the claimed effect = %+v, want a read that names no unit", claimed.GetEffect())
	}
	acknowledged, err := agent.client.Ack(ctx, &agentv1.AckRequest{AgentId: agent.agentID, AttemptId: claimed.GetAttemptId(), Fence: claimed.GetFence()})
	if err != nil || !acknowledged.GetAccepted() {
		t.Fatalf("ack = %+v (%v)", acknowledged, err)
	}

	executor := agentclient.Executor{Run: container.run}
	worked := executor.Execute(ctx, claimed.GetEffect(), claimed.GetProbe())
	if worked.RefusalKind != "" {
		t.Fatalf("the read was refused: %+v", worked)
	}

	request := &agentv1.ResultRequest{
		AgentId:             agent.agentID,
		AttemptId:           claimed.GetAttemptId(),
		Fence:               claimed.GetFence(),
		Outcome:             effect.OutcomeObserved,
		Probe:               worked.Probe,
		ObservedState:       worked.ObservedState,
		EffectivePrivileges: worked.EffectivePrivileges,
	}
	recorded, err := agent.client.Result(ctx, request)
	if err != nil || !recorded.GetAccepted() {
		t.Fatalf("record the read = %+v (%v)", recorded, err)
	}
}

func preflightReport(t *testing.T, f *fixture, token string, hostID string) map[string]any {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodGet, "/api/v1/clusters/"+t0Cluster+"/hosts/"+hostID+"/privilege-preflight", nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("read the privilege preflight report = %d (%s)", status, body)
	}
	var report map[string]any
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("decode the report %q: %v", body, err)
	}
	return report
}

func runPRIVP(t *testing.T) {
	clearRecord(t, t0CasePRIVP)

	list, manifest := emittedListB(t)
	account := manifest.Principals[privilege.PrincipalB].Account
	container := buildSudoContainer(t, account)
	container.sudoers = list.Sudoers

	observed := make([]string, 0, 12)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		container.sudoers = list.Sudoers
		f := newFixture(t, db, "", withPrivilegePreflight())
		held := f.take(t)
		f.bootstrap(t)
		token := f.createToken(t, f.client, f.signIn(t, f.client, t0Actor, t0Password))
		f.startChannel(t, f.identity)
		agent := f.enrol(t,
			inventory.IntendedRole{Role: "namenode", Instance: "nn1"},
			inventory.IntendedRole{Role: "datanode", Instance: "dn7"},
		)

		hosts, err := f.inventory.ListHosts(ctx, t0Cluster)
		if err != nil || len(hosts) != 1 {
			t.Fatalf("list the hosts = %+v (%v)", hosts, err)
		}
		hostID := hosts[0].HostID

		readEffectivePrivileges(t, f, agent, held.Epoch, token, "priv-p-complete", container)
		report := preflightReport(t, f, token, hostID)
		if report["state"] != effect.StateListed {
			t.Fatalf("the report of the installed list = %v", report)
		}
		if missing, _ := report["missing"].([]any); len(missing) != 0 {
			t.Fatalf("the installed list left %v missing", missing)
		}
		if placements, _ := report["placements"].([]any); len(placements) != 2 {
			t.Fatalf("the report covers %v, want both intended role instances", placements)
		}

		container.sudoers = withoutLine(list.Sudoers, removedEntry)
		readEffectivePrivileges(t, f, agent, held.Epoch, token, "priv-p-removed", container)
		report = preflightReport(t, f, token, hostID)
		missing, _ := report["missing"].([]any)
		if len(missing) != 1 {
			t.Fatalf("the report after removing one entry = %v", report)
		}
		gap := missing[0].(map[string]any)
		if gap["entry"] != removedEntry || gap["account"] != account || gap["reason"] != privilegepreflight.ReasonNoListEntry {
			t.Fatalf("the reported gap = %v, want the exact line to add and the list it belongs to", gap)
		}

		status, body := f.do(t, f.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/operations", roleOperationBody("priv-p-roles", t0HostName), bearerHeader(token))
		if status != http.StatusCreated {
			t.Fatalf("submit the role operation = %d (%s)", status, body)
		}
		var submitted struct {
			OperationID string `json:"operation_id"`
		}
		if err := json.Unmarshal([]byte(body), &submitted); err != nil {
			t.Fatalf("decode the submission %q: %v", body, err)
		}

		status, body = f.do(t, f.client, http.MethodGet, "/api/v1/clusters/"+t0Cluster+"/operations/"+submitted.OperationID, nil, bearerHeader(token))
		if status != http.StatusOK {
			t.Fatalf("read the role operation = %d (%s)", status, body)
		}
		var detail struct {
			Steps []struct {
				Intents []struct {
					Ref              string `json:"ref"`
					State            string `json:"state"`
					PreflightRefusal string `json:"preflight_refusal"`
					RefusalKind      string `json:"refusal_kind"`
					Attempts         []any  `json:"attempts"`
				} `json:"intents"`
			} `json:"steps"`
		}
		if err := json.Unmarshal([]byte(body), &detail); err != nil {
			t.Fatalf("decode the operation %q: %v", body, err)
		}
		if len(detail.Steps) != 1 || len(detail.Steps[0].Intents) != 2 {
			t.Fatalf("the role operation carries %s", body)
		}
		refused := detail.Steps[0].Intents[1]
		covered := detail.Steps[0].Intents[0]
		if refused.Ref != "namenode/"+t0HostName+"/nn1" || refused.State != operation.StateFailed || refused.PreflightRefusal != privilegepreflight.ReasonNoListEntry {
			t.Fatalf("the role instance with a missing entry = %+v", refused)
		}
		if covered.Ref != "datanode/"+t0HostName+"/dn7" || covered.State != operation.StateNotRun {
			t.Fatalf("the covered role instance = %+v", covered)
		}

		claimed, err := agent.client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agent.agentID, EpochSeen: held.Epoch, AgentVersion: t0Version})
		if err != nil {
			t.Fatalf("claim the role operation: %v", err)
		}
		if !claimed.GetHasWork() || claimed.GetTargetRef() != "datanode/"+t0HostName+"/dn7" {
			t.Fatalf("the claim received %+v, want only the covered role instance", claimed)
		}
		if _, err := agent.client.Ack(ctx, &agentv1.AckRequest{AgentId: agent.agentID, AttemptId: claimed.GetAttemptId(), Fence: claimed.GetFence()}); err != nil {
			t.Fatalf("ack the role intent: %v", err)
		}
		recorded, err := agent.client.Result(ctx, &agentv1.ResultRequest{
			AgentId:       agent.agentID,
			AttemptId:     claimed.GetAttemptId(),
			Fence:         claimed.GetFence(),
			Outcome:       effect.OutcomeObserved,
			Probe:         claimed.GetProbe(),
			ObservedState: effect.StateActive,
		})
		if err != nil || !recorded.GetAccepted() {
			t.Fatalf("record the covered role instance = %+v (%v)", recorded, err)
		}

		empty, err := agent.client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agent.agentID, EpochSeen: held.Epoch, AgentVersion: t0Version})
		if err != nil {
			t.Fatalf("claim again: %v", err)
		}
		if empty.GetHasWork() {
			t.Fatalf("the refused role instance was claimed as %+v", empty)
		}

		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "privilege_preflight_record"); n != 2 {
			t.Fatalf("recorded reports = %d, want one per read", n)
		}

		observed = append(observed,
			string(db.Engine())+": in a container with real sudo the Agent ran "+entry.SudoPath+" "+entry.NonInteractive+" -l and nothing else, and the report covered both intended role instances",
			string(db.Engine())+": removing the line for "+removedEntry+" from the installed list reported that exact line, the list "+account+" and the reason "+privilegepreflight.ReasonNoListEntry,
			string(db.Engine())+": the missing entry refused only the namenode intent, while the datanode intent was claimed over the agent channel and completed",
			string(db.Engine())+": the report was recorded once per read in the management audit chain and read back through the authenticated API",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CasePRIVP,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI, one management database process per engine and one container with real sudo for the privilege read; container sudo behaviour is not the admitted operating system's behaviour",
		FaultClass:         faultNone,
		Engines:            "postgres, mysql",
		WhatItProves:       "Reading effective privileges runs sudo -n -l and nothing else, the report names every missing line with the exact entry to add and the list it belongs to, and a missing entry refuses only the affected role while the other role instance on the same host is claimed and completed.",
		WhatItDoesNotProve: "The admitted operating system's sudo policy: the container's sudo build, its defaults and its listpw behaviour are not those of an admitted EL8 or EL9 host, and no accepted-estate privilege case is claimed here.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/PRIV-P ./tests/t0",
		Observed:           observed,
	})
}
