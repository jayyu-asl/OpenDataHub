package seama_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/synthetic"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	syntheticDirectory       = "../../internal/adapter/synthetic/testdata"
	definitionSchema         = "../../contracts/definitions/definition.schema.json"
	componentService         = "synthetic"
	componentRole            = "synthetic-worker"
	componentInstance        = "syn1"
	componentHostName        = "synthetic-host.example"
	componentHostFingerprint = "SHA256:1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f809"
)

type componentFixture struct {
	*fixture
	hostRoot string
}

func newComponentFixture(t *testing.T, db *store.DB) *componentFixture {
	t.Helper()

	hostRoot := t.TempDir()
	script := filepath.Join(hostRoot, "payload", "bin", "synthetic-component")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatalf("create the payload directory: %v", err)
	}
	source, err := os.ReadFile(filepath.Join(syntheticDirectory, "component.sh"))
	if err != nil {
		t.Fatalf("read the scripted component: %v", err)
	}
	if err := os.WriteFile(script, source, 0o755); err != nil {
		t.Fatalf("place the scripted component: %v", err)
	}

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
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: holdingEpoch{}, Attempts: attempts})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	definitions, err := definition.LoadAll(syntheticDirectory, definitionSchema)
	if err != nil {
		t.Fatalf("load the synthetic definition: %v", err)
	}
	adapters, err := adapter.NewRegistry(synthetic.New(synthetic.Options{Root: filepath.Join(hostRoot, "payload")}))
	if err != nil {
		t.Fatalf("register the synthetic adapter: %v", err)
	}
	components, err := component.New(component.Options{
		Inventory:   inventoryService,
		Attempts:    attempts,
		Operations:  operations,
		Definitions: definitions,
		Adapters:    adapters,
		Target: func(context.Context, inventory.Host, string) (adapter.Target, error) {
			return synthetic.LocalTarget{}, nil
		},
		DB: db,
	})
	if err != nil {
		t.Fatalf("build the component service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		Component: components,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &componentFixture{
		fixture:  &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts},
		hostRoot: hostRoot,
	}
}

func (f *componentFixture) startComponent(t *testing.T) {
	t.Helper()

	marker := filepath.Join(f.hostRoot, "payload", "bin", "synthetic-component")
	result, err := (synthetic.LocalTarget{}).Run(context.Background(), []string{marker, "serve", componentInstance}, nil)
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("start the scripted component: %+v %v", result, err)
	}
}

func componentOperationsPath(cluster, hostID, service, role, instance string) string {
	return hostsPath(cluster) + "/" + hostID + "/components/" + service + "/roles/" + role + "/instances/" + instance + "/operations"
}

func componentExecutionPath(cluster, hostID, service, role, instance, operationID string) string {
	return componentOperationsPath(cluster, hostID, service, role, instance) + "/" + operationID + "/execution"
}

func componentOperationPath(cluster, hostID, service, role, instance, operationID string) string {
	return componentOperationsPath(cluster, hostID, service, role, instance) + "/" + operationID
}

func seedComponentHost(t *testing.T, f *componentFixture, token string) string {
	t.Helper()

	cluster := submit(t, f.fixture, token, clustersPath, map[string]any{"name": clusterA})
	if cluster.Status != http.StatusCreated {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	host := submit(t, f.fixture, token, hostsPath(clusterA), map[string]any{
		"dns_name":                 componentHostName,
		"ssh_host_key_fingerprint": componentHostFingerprint,
		"intended_roles": []map[string]any{
			roleReference(componentRole, componentInstance),
		},
	})
	if host.Status != http.StatusCreated {
		t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
	}
	return field(t, host, "host_id")
}

func submittedOperationID(t *testing.T, response apiResponse) string {
	t.Helper()

	return stringField(t, componentRecord(t, response), "operation_id")
}

func componentRecord(t *testing.T, response apiResponse) map[string]any {
	t.Helper()

	return object(t, response.Body["operation"])
}

func componentIntents(t *testing.T, record map[string]any) []map[string]any {
	t.Helper()

	steps, ok := record["steps"].([]any)
	if !ok || len(steps) == 0 {
		t.Fatalf("record carries no steps: %v", record)
	}
	intents := make([]map[string]any, 0, len(steps))
	for _, item := range steps {
		step := object(t, item)
		declared, ok := step["intents"].([]any)
		if !ok || len(declared) == 0 {
			t.Fatalf("step %v carries no target intent", step["name"])
		}
		for _, intent := range declared {
			intents = append(intents, object(t, intent))
		}
	}
	return intents
}

func componentSteps(t *testing.T, response apiResponse) []map[string]any {
	t.Helper()

	declared, ok := response.Body["steps"].([]any)
	if !ok || len(declared) == 0 {
		t.Fatalf("run report carries no steps: %s", response.Raw)
	}
	steps := make([]map[string]any, 0, len(declared))
	for _, item := range declared {
		steps = append(steps, object(t, item))
	}
	return steps
}

func stringField(t *testing.T, record map[string]any, name string) string {
	t.Helper()

	value, ok := record[name].(string)
	if !ok {
		t.Fatalf("record carries no string %q: %v", name, record)
	}
	return value
}
