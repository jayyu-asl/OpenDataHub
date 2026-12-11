package seama_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	configurationDefinitionsPath  = "../../contracts/definitions"
	configurationDefinitionSchema = "../../contracts/definitions/definition.schema.json"
	configurationDefinition       = "zookeeper"
	configurationRole             = "zookeeper-voter"
	configurationChangeAction     = "configuration_change"
	configurationChangeKind       = "configuration_change"
)

func configurationPath(role string) string {
	return "/api/v1/clusters/" + clusterA + "/configuration/" + configurationDefinition + "/" + role
}

func configurationPreviewPath(role string) string {
	return configurationPath(role) + "/preview"
}

func configurationChangesPath(role string) string {
	return configurationPath(role) + "/changes"
}

func configurationChangePath(role string, version string) string {
	return configurationChangesPath(role) + "/" + version
}

func newConfigurationFixture(t *testing.T, db *store.DB) *fixture {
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
	definitions, err := definition.LoadAll(configurationDefinitionsPath, configurationDefinitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: holdingEpoch{}, Attempts: attempts})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	configurationService, err := configuration.New(configuration.Options{
		DB:             db,
		Definitions:    definitions,
		DefinitionRoot: configurationDefinitionsPath,
		Operations:     operations,
		Epoch:          holdingEpoch{},
	})
	if err != nil {
		t.Fatalf("build the configuration service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:         db,
		Auth:          service,
		Inventory:     inventoryService,
		Operation:     operations,
		Configuration: configurationService,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts}
}

func zookeeperValues() map[string]any {
	return map[string]any{
		"clientPort": "2181",
		"tickTime":   "2000",
		"dataDir":    "/var/lib/zookeeper",
		"initLimit":  "10",
		"syncLimit":  "5",
	}
}

func seedZookeeperCluster(t *testing.T, f *fixture, csrfToken string, placements [][]string) {
	t.Helper()

	cluster := f.call(t, http.MethodPost, clustersPath, map[string]any{"name": clusterA}, csrf(csrfToken))
	if cluster.Status != http.StatusCreated {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	for index, placement := range placements {
		roles := make([]any, 0, len(placement))
		for _, instance := range placement {
			roles = append(roles, intendedRole(configurationRole, instance))
		}
		created := f.call(t, http.MethodPost, hostsPath(clusterA), map[string]any{
			"dns_name":                 hostName(index),
			"ssh_host_key_fingerprint": "SHA256:zookeeper-" + hostName(index),
			"intended_roles":           roles,
		}, csrf(csrfToken))
		if created.Status != http.StatusCreated {
			t.Fatalf("create host = %d (%s)", created.Status, created.Raw)
		}
	}
}

func hostName(index int) string {
	return string(rune('a'+index)) + ".zookeeper.example.test"
}

func countRows(t *testing.T, db *store.DB, query string) int {
	t.Helper()

	var total int
	if err := db.SQL().QueryRowContext(context.Background(), query).Scan(&total); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return total
}

func TestAConfigurationChangeIsPreviewedAndThenSubmittedThroughTheApi(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newConfigurationFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))
		seedZookeeperCluster(t, f, field(t, administrator, "csrf_token"), [][]string{{"zk1"}, {"zk2"}, {"zk3"}})

		previewed := f.call(t, http.MethodPost, configurationPreviewPath(configurationRole), map[string]any{
			"baseline":  zookeeperValues(),
			"overrides": map[string]any{"zk2": map[string]any{"clientPort": "2182"}},
		}, administratorCSRF)
		if previewed.Status != http.StatusOK {
			t.Fatalf("preview = %d (%s)", previewed.Status, previewed.Raw)
		}
		version, _ := previewed.Body["version"].(float64)
		if int(version) != 1 {
			t.Fatalf("preview version = %v, want 1", previewed.Body["version"])
		}
		diff, _ := previewed.Body["diff"].([]any)
		if len(diff) != 15 {
			t.Fatalf("preview diff = %d entries, want one per key and voter", len(diff))
		}
		if countRows(t, db, "SELECT count(*) FROM operation") != 0 || countRows(t, db, "SELECT count(*) FROM configuration_change") != 0 {
			t.Fatalf("the preview recorded something")
		}

		submitted := f.call(t, http.MethodPost, configurationChangesPath(configurationRole), map[string]any{
			"idempotency_key": "zookeeper-first",
			"baseline":        zookeeperValues(),
			"overrides":       map[string]any{"zk2": map[string]any{"clientPort": "2182"}},
		}, administratorCSRF)
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit = %d (%s)", submitted.Status, submitted.Raw)
		}
		changeID := field(t, submitted, "change_id")
		operationID := field(t, submitted, "operation_id")
		if changeID == "" || operationID == "" {
			t.Fatalf("submitted change carries no identity: %s", submitted.Raw)
		}
		if field(t, submitted, "actor") != managerUsername {
			t.Fatalf("change actor = %q, want the submitting identity", field(t, submitted, "actor"))
		}

		read := f.call(t, http.MethodGet, configurationChangePath(configurationRole, "1"), nil, administratorCSRF)
		if read.Status != http.StatusOK {
			t.Fatalf("read change = %d (%s)", read.Status, read.Raw)
		}
		if field(t, read, "change_id") != changeID || field(t, read, "operation_id") != operationID {
			t.Fatalf("read change = %s, want the submitted change", read.Raw)
		}
		files, _ := read.Body["files"].([]any)
		if len(files) != 3 {
			t.Fatalf("read change files = %d, want one per voter", len(files))
		}

		listed := f.call(t, http.MethodGet, configurationChangesPath(configurationRole), nil, administratorCSRF)
		if listed.Status != http.StatusOK {
			t.Fatalf("list changes = %d (%s)", listed.Status, listed.Raw)
		}
		changes, _ := listed.Body["changes"].([]any)
		if len(changes) != 1 {
			t.Fatalf("listed changes = %d, want 1", len(changes))
		}

		if countRows(t, db, "SELECT count(*) FROM operation WHERE kind = '"+configurationChangeKind+"'") != 1 {
			t.Fatalf("the change carries no configuration operation")
		}
		if countRows(t, db, "SELECT count(*) FROM target_intent") != 3 {
			t.Fatalf("the plan does not carry one target per voter")
		}
		row := requireLastAudit(t, auditChain(t, db), configurationChangeAction)
		if row.ObjectID != changeID || row.Actor != managerUsername {
			t.Fatalf("audit row = %+v, want the change attributed to its actor", row)
		}
		if row.Detail["operation_id"] != operationID {
			t.Fatalf("audit detail = %+v, want the operation", row.Detail)
		}
	})
}

func TestARefusedConfigurationValueChangesNothing(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newConfigurationFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))
		seedZookeeperCluster(t, f, field(t, administrator, "csrf_token"), [][]string{{"zk1"}, {"zk2"}, {"zk3"}})

		impossiblePort := zookeeperValues()
		impossiblePort["clientPort"] = "70000"
		refused := f.call(t, http.MethodPost, configurationChangesPath(configurationRole), map[string]any{
			"idempotency_key": "zookeeper-impossible",
			"baseline":        impossiblePort,
		}, administratorCSRF)
		requireRefusal(t, refused, http.StatusBadRequest, "invalid_request")
		_, params := refusal(t, refused)
		if params["reason"] != "value_out_of_range" || params["field"] != "clientPort" {
			t.Fatalf("refusal params = %v, want the port named", params)
		}

		previewed := f.call(t, http.MethodPost, configurationPreviewPath(configurationRole), map[string]any{
			"baseline": impossiblePort,
		}, administratorCSRF)
		requireRefusal(t, previewed, http.StatusBadRequest, "invalid_request")

		impossibleMemory := zookeeperValues()
		impossibleMemory["tickTime"] = "0"
		refusedPlan := f.call(t, http.MethodPost, configurationChangesPath(configurationRole), map[string]any{
			"idempotency_key": "zookeeper-plan",
			"baseline":        impossibleMemory,
		}, administratorCSRF)
		requireRefusal(t, refusedPlan, http.StatusBadRequest, "invalid_request")

		for _, query := range []string{
			"SELECT count(*) FROM operation",
			"SELECT count(*) FROM target_intent",
			"SELECT count(*) FROM configuration_change",
			"SELECT count(*) FROM configuration_group",
		} {
			if countRows(t, db, query) != 0 {
				t.Fatalf("%s = %d, want nothing recorded", query, countRows(t, db, query))
			}
		}
		if countRows(t, db, "SELECT count(*) FROM management_audit WHERE action IN ('"+configurationChangeAction+"', 'operation_submit')") != 0 {
			t.Fatalf("a refused value recorded an audit row")
		}
	})
}

func TestTwoVotersOnOneHostMayNotShareTheClientPortAndStillLackTheDistinctHostsPrerequisite(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newConfigurationFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))
		seedZookeeperCluster(t, f, field(t, administrator, "csrf_token"), [][]string{{"zk1", "zk2"}, {"zk3"}})

		refused := f.call(t, http.MethodPost, configurationChangesPath(configurationRole), map[string]any{
			"idempotency_key": "zookeeper-shared-host",
			"baseline":        zookeeperValues(),
		}, administratorCSRF)
		requireRefusal(t, refused, http.StatusBadRequest, "invalid_request")
		_, params := refusal(t, refused)
		if params["reason"] != "value_repeated_on_shared_host" || params["host"] != hostName(0) {
			t.Fatalf("refusal params = %v, want the shared host named", params)
		}

		accepted := f.call(t, http.MethodPost, configurationChangesPath(configurationRole), map[string]any{
			"idempotency_key": "zookeeper-shared-host-override",
			"baseline":        zookeeperValues(),
			"overrides":       map[string]any{"zk2": map[string]any{"clientPort": "2182"}},
		}, administratorCSRF)
		if accepted.Status == http.StatusCreated {
			t.Fatalf("two voters on one host with distinct ports were accepted: %s", accepted.Raw)
		}
		requireRefusal(t, accepted, http.StatusBadRequest, "invalid_request")
		_, params = refusal(t, accepted)
		if params["reason"] != "prerequisite_unsatisfied" || params["prerequisite"] != "distinct_hosts" {
			t.Fatalf("refusal params = %v, want the distinct-hosts prerequisite", params)
		}
	})
}
