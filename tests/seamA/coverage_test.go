package seama_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/coverage"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
	"net/http/httptest"
	"time"
)

const (
	roleManifestPath         = "../../contracts/roles/starter-set.json"
	roleSchemaPath           = "../../contracts/roles/role-manifest.schema.json"
	distributionManifestPath = "../../contracts/distribution/distribution-manifest.json"
	distributionSchemaPath   = "../../contracts/distribution/distribution-manifest.schema.json"

	coveragePath = "/api/v1/clusters/{cluster}/privilege-coverage"
)

func clusterCoveragePath(cluster string) string {
	return "/api/v1/clusters/" + cluster + "/privilege-coverage"
}

func deploymentEmitted(t *testing.T) privilege.Emitted {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	pinned, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the distribution manifest: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	return emitted
}

func withoutEntry(emitted privilege.Emitted, key string, text string) privilege.Emitted {
	selected, declared := emitted.List(key)
	lists := make([]privilege.List, 0, len(emitted.Lists))
	for _, list := range emitted.Lists {
		if declared && list.Account == selected.Account {
			kept := make([]privilege.Entry, 0, len(list.Entries))
			for _, item := range list.Entries {
				if item.Text() == text {
					continue
				}
				kept = append(kept, item)
			}
			list.Entries = kept
		}
		lists = append(lists, list)
	}
	emitted.Lists = lists
	return emitted
}

func newCoverageFixture(t *testing.T, db *store.DB, emitted privilege.Emitted) *fixture {
	t.Helper()

	service, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           holdingEpoch{},
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}
	inventoryService, err := inventory.New(inventory.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	coverageService, err := coverage.New(coverage.Options{DB: db, Manifest: manifest, Emitted: emitted})
	if err != nil {
		t.Fatalf("build the coverage service: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{}, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: holdingEpoch{}, Attempts: attempts, Coverage: coverageService, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		Coverage:  coverageService,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts}
}

func seedHostWithIntendedRoles(t *testing.T, f *fixture, token string, dnsName string, fingerprint string, roles ...map[string]any) {
	t.Helper()

	cluster := submit(t, f, token, clustersPath, map[string]any{"name": clusterA})
	if cluster.Status != http.StatusCreated {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	body := map[string]any{
		"dns_name":                 dnsName,
		"ssh_host_key_fingerprint": fingerprint,
	}
	if len(roles) > 0 {
		body["intended_roles"] = roles
	}
	host := submit(t, f, token, hostsPath(clusterA), body)
	if host.Status != http.StatusCreated {
		t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
	}
}

func coverageReport(t *testing.T, f *fixture, token string) map[string]any {
	t.Helper()

	response := read(t, f, token, clusterCoveragePath(clusterA))
	if response.Status != http.StatusOK {
		t.Fatalf("coverage status = %d (%s)", response.Status, response.Raw)
	}
	return response.Body
}

func placementsOf(t *testing.T, report map[string]any) []map[string]any {
	t.Helper()

	list, ok := report["placements"].([]any)
	if !ok {
		t.Fatalf("placements = %v, want a list", report["placements"])
	}
	placements := make([]map[string]any, 0, len(list))
	for _, item := range list {
		placements = append(placements, object(t, item))
	}
	return placements
}

func listCounts(t *testing.T, report map[string]any) map[string]int {
	t.Helper()

	list, ok := report["lists"].([]any)
	if !ok {
		t.Fatalf("lists = %v, want a list", report["lists"])
	}
	counts := map[string]int{}
	for _, item := range list {
		entry := object(t, item)
		account, _ := entry["account"].(string)
		entries, _ := entry["entries"].(float64)
		counts[account] = int(entries)
	}
	return counts
}

func TestCoverageIsComputedForEveryIntendedRoleInstance(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newCoverageFixture(t, db, deploymentEmitted(t))
		token := operatorToken(t, f)
		seedHostWithIntendedRoles(t, f, token, hostA, fingerprintA,
			intendedRole("namenode", "nn1"),
			intendedRole("datanode", "dn7"),
			intendedRole("manager", ""),
		)

		report := coverageReport(t, f, token)
		placements := placementsOf(t, report)
		if len(placements) != 3 {
			t.Fatalf("placements = %v, want the three intended role instances", placements)
		}
		if placements[0]["role"] != "datanode" || placements[0]["instance"] != "dn7" || placements[0]["unit"] != "odh-datanode-dn7.service" {
			t.Fatalf("the variable-count placement = %v", placements[0])
		}
		if placements[1]["role"] != "manager" || placements[1]["account"] != "odh-manager" || placements[1]["unit"] != "odh-manager.service" {
			t.Fatalf("the management placement = %v", placements[1])
		}
		if placements[2]["role"] != "namenode" || placements[2]["account"] != "odh-agent" || placements[2]["unit"] != "odh-namenode-nn1.service" {
			t.Fatalf("the fixed placement = %v", placements[2])
		}
		for _, placement := range placements {
			entries := items(t, placement["entries"])
			want := 3
			if placement["role"] == "namenode" {
				want = 13
			}
			if len(entries) != want {
				t.Fatalf("placement %v carries %d required entries, want %d", placement, len(entries), want)
			}
			hosts := items(t, placement["hosts"])
			if len(hosts) != 1 || hosts[0] != hostA {
				t.Fatalf("placement %v carries the hosts %v", placement, hosts)
			}
		}

		uncovered, ok := report["uncovered"].([]any)
		if !ok || len(uncovered) != 0 {
			t.Fatalf("uncovered = %v, want none", report["uncovered"])
		}

		counts := listCounts(t, report)
		if counts["odh-manager"] == 0 || counts["odh-agent"] == 0 {
			t.Fatalf("list entry counts = %v, want both shared lists", counts)
		}
	})
}

func TestAnUncoveredRoleFailsTheDeploymentAtPlanTime(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newCoverageFixture(t, db, deploymentEmitted(t))
		token := operatorToken(t, f)
		seedHostWithIntendedRoles(t, f, token, hostA, fingerprintA,
			intendedRole("namenode", "nn1"),
			intendedRole("hive-metastore", "hms3"),
		)

		report := coverageReport(t, f, token)
		before := listCounts(t, report)
		uncovered := items(t, report["uncovered"])
		if len(uncovered) != 1 {
			t.Fatalf("uncovered = %v, want the role the lists do not cover", report["uncovered"])
		}
		gap := object(t, uncovered[0])
		if gap["role"] != "hive-metastore" || gap["instance"] != "hms3" || gap["reason"] != coverage.ReasonUndeclaredRole {
			t.Fatalf("gap = %v", gap)
		}

		refused := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-uncovered", restartPlan()))
		requireRefusal(t, refused, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, refused)
		if params["reason"] != coverage.ReasonRoleNotCovered || params["role"] != "hive-metastore" || params["instance"] != "hms3" {
			t.Fatalf("refusal params = %v, want the uncovered role named", params)
		}

		if got := count(t, db, "SELECT count(*) FROM operation"); got != 0 {
			t.Fatalf("operations = %d, want none", got)
		}
		if got := count(t, db, "SELECT count(*) FROM target_intent"); got != 0 {
			t.Fatalf("target intents = %d, want none", got)
		}
		if rows := auditsWithAction(auditChain(t, db), "operation_submit"); len(rows) != 0 {
			t.Fatalf("operation_submit rows = %v, want none", rows)
		}

		again := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-uncovered-again", restartPlan()))
		requireRefusal(t, again, http.StatusConflict, api.CodeConflict)

		wide := submit(t, f, token, managerOperationsPath, submitBody("key-uncovered-wide", restartPlan()))
		requireRefusal(t, wide, http.StatusConflict, api.CodeConflict)
		_, wideParams := refusal(t, wide)
		if wideParams["role"] != "hive-metastore" {
			t.Fatalf("Manager-wide refusal params = %v, want the uncovered role named", wideParams)
		}

		after := listCounts(t, coverageReport(t, f, token))
		if after["a"] != before["a"] || after["b"] != before["b"] {
			t.Fatalf("the shared lists changed from %v to %v", before, after)
		}
		if len(items(t, coverageReport(t, f, token)["uncovered"])) != 1 {
			t.Fatal("the refusal closed the gap by itself")
		}
	})
}

func TestARemovedListEntryFailsTheDeploymentAndNamesTheRole(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		reduced := withoutEntry(emitted, rolemanifest.Agent, "/usr/bin/systemctl start odh-namenode-nn1.service")

		f := newCoverageFixture(t, db, reduced)
		token := operatorToken(t, f)
		seedHostWithIntendedRoles(t, f, token, hostA, fingerprintA, intendedRole("namenode", "nn1"))

		report := coverageReport(t, f, token)
		uncovered := items(t, report["uncovered"])
		if len(uncovered) != 1 {
			t.Fatalf("uncovered = %v, want the role whose entry was removed", report["uncovered"])
		}
		gap := object(t, uncovered[0])
		if gap["role"] != "namenode" || gap["instance"] != "nn1" || gap["reason"] != coverage.ReasonNoListEntry {
			t.Fatalf("gap = %v", gap)
		}
		if gap["entry"] != "/usr/bin/systemctl start odh-namenode-nn1.service" || gap["account"] != "odh-agent" {
			t.Fatalf("gap = %v, want the missing entry on the agent's list", gap)
		}

		refused := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-removed", restartPlan()))
		requireRefusal(t, refused, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, refused)
		if params["role"] != "namenode" || params["reason"] != coverage.ReasonRoleNotCovered {
			t.Fatalf("refusal params = %v", params)
		}
		if got := count(t, db, "SELECT count(*) FROM operation"); got != 0 {
			t.Fatalf("operations = %d, want none", got)
		}
		if got := listCounts(t, coverageReport(t, f, token)); got["odh-agent"] != len(reduced.Lists[1].Entries) {
			t.Fatalf("agent's list entry count = %d, want %d", got["odh-agent"], len(reduced.Lists[1].Entries))
		}
	})
}

func TestTheApiOffersNoWayToWidenASharedList(t *testing.T) {
	t.Parallel()

	document, err := app.Spec()
	if err != nil {
		t.Fatalf("generate the document: %v", err)
	}
	var parsed struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(document, &parsed); err != nil {
		t.Fatalf("parse the document: %v", err)
	}

	for path, methods := range parsed.Paths {
		for method := range methods {
			if method == "get" {
				continue
			}
			if bytes.Contains([]byte(path), []byte("privilege")) || bytes.Contains([]byte(path), []byte("sudoers")) {
				t.Fatalf("the API exposes %s %s, which could write a shared list", method, path)
			}
		}
	}
}
