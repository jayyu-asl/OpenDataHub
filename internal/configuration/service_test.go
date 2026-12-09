package configuration_test

import (
	"context"
	"sort"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	testCluster   = "cluster-a"
	testActor     = "operator@example"
	zkHostA       = "host-a.example"
	zkHostB       = "host-b.example"
	zkHostC       = "host-c.example"
	changeAction  = "configuration_change"
	operationKind = "configuration_change"
)

type stubEpoch struct{}

func (stubEpoch) Holds() bool { return true }

func (stubEpoch) Value() int64 { return 1 }

func newService(t *testing.T, db *store.DB) *configuration.Service {
	t.Helper()

	registry, err := definition.LoadAll(definitionsDir, definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: stubEpoch{}})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: stubEpoch{}, Attempts: attempts})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	service, err := configuration.New(configuration.Options{
		DB:             db,
		Definitions:    registry,
		DefinitionRoot: definitionsDir,
		Operations:     operations,
		Epoch:          stubEpoch{},
	})
	if err != nil {
		t.Fatalf("build the configuration service: %v", err)
	}
	return service
}

func placeVoters(t *testing.T, db *store.DB, hosts ...string) {
	t.Helper()

	placements := map[string][]string{}
	for index, host := range hosts {
		placements[host] = []string{[]string{"zk1", "zk2", "zk3"}[index]}
	}
	placeRole(t, db, placements)
}

func placeRole(t *testing.T, db *store.DB, placements map[string][]string) {
	t.Helper()

	hostsService, err := inventory.New(inventory.Options{DB: db, Epoch: stubEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	principal := api.Principal{Identity: testActor, Effective: testActor}
	if _, err := hostsService.CreateCluster(context.Background(), principal, testCluster); err != nil {
		t.Fatalf("create the cluster: %v", err)
	}

	hosts := make([]string, 0, len(placements))
	for host := range placements {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	for index, host := range hosts {
		intended := make([]inventory.IntendedRole, 0, len(placements[host]))
		for _, instance := range placements[host] {
			intended = append(intended, inventory.IntendedRole{Role: zookeeperRole, Instance: instance})
		}
		fingerprint := "SHA256:placeholder-" + string(rune('a'+index))
		if _, err := hostsService.CreateHost(context.Background(), principal, testCluster, host, fingerprint, intended); err != nil {
			t.Fatalf("create the host %s: %v", host, err)
		}
	}
}

func submitChange(t *testing.T, service *configuration.Service, key string, baseline map[string]string, overrides map[string]map[string]string) (configuration.Change, error) {
	t.Helper()

	return service.Submit(context.Background(), configuration.ChangeInput{
		PreviewInput: configuration.PreviewInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Baseline:   baseline,
			Overrides:  overrides,
		},
		IdempotencyKey: key,
		Actor:          testActor,
		Effective:      testActor,
	})
}

func count(t *testing.T, db *store.DB, query string, args ...any) int {
	t.Helper()

	var total int
	if err := db.SQL().QueryRowContext(context.Background(), store.Bind(db.Engine(), query), args...).Scan(&total); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return total
}

func TestAnAcceptedChangeIsAVersionedDiffAttributableToTheActorAndTheOperation(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		first, err := submitChange(t, service, "first", zookeeperBaseline(), nil)
		if err != nil {
			t.Fatalf("the first change was refused: %v", err)
		}
		if first.Version != 1 || len(first.Diff) != 15 || len(first.Files) != 3 {
			t.Fatalf("first change = version %d, %d diff entries, %d files", first.Version, len(first.Diff), len(first.Files))
		}
		if first.Actor != testActor || first.OperationID == "" {
			t.Fatalf("first change actor = %q, operation = %q", first.Actor, first.OperationID)
		}
		if count(t, db, "SELECT count(*) FROM configuration_change_file WHERE change_id = ?", first.ChangeID) != 3 {
			t.Fatalf("the rendered files were not recorded")
		}

		raised := zookeeperBaseline()
		raised["tickTime"] = "4000"
		second, err := submitChange(t, service, "second", raised, map[string]map[string]string{"zk2": {"clientPort": "2182"}})
		if err != nil {
			t.Fatalf("the second change was refused: %v", err)
		}
		if second.Version != 2 {
			t.Fatalf("second version = %d, want 2", second.Version)
		}
		if second.OperationID == first.OperationID {
			t.Fatalf("both changes carry the operation %q", second.OperationID)
		}

		layers := map[string]string{}
		for _, entry := range second.Diff {
			layers[entry.Instance+"/"+entry.Key] = entry.Layer
		}
		if layers["zk2/clientPort"] != configuration.LayerOverride {
			t.Fatalf("zk2 clientPort layer = %q, want override", layers["zk2/clientPort"])
		}
		if layers["zk1/tickTime"] != configuration.LayerBaseline {
			t.Fatalf("zk1 tickTime layer = %q, want baseline", layers["zk1/tickTime"])
		}

		stored, err := service.Change(context.Background(), testCluster, "zookeeper", zookeeperRole, 2)
		if err != nil {
			t.Fatalf("read the second change: %v", err)
		}
		if stored.Actor != testActor || stored.OperationID != second.OperationID || len(stored.Files) != 3 {
			t.Fatalf("stored change = %+v", stored)
		}
		if count(t, db, "SELECT count(*) FROM operation WHERE kind = ?", operationKind) != 2 {
			t.Fatalf("the changes were not submitted as %s operations", operationKind)
		}
		if count(t, db, "SELECT count(*) FROM target_intent i JOIN operation_step s ON s.step_id = i.step_id JOIN operation o ON o.operation_id = s.operation_id WHERE o.kind = ?", operationKind) != 6 {
			t.Fatalf("the plans do not carry one target per voter")
		}
		if count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND object_id = ?", changeAction, second.ChangeID) != 1 {
			t.Fatalf("the change carries no audit row")
		}
	})
}

func TestThePreviewShowsTheDiffAndRecordsNothing(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		preview, err := service.Preview(context.Background(), configuration.PreviewInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Baseline:   zookeeperBaseline(),
			Overrides:  map[string]map[string]string{"zk3": {"clientPort": "2183"}},
		})
		if err != nil {
			t.Fatalf("the preview was refused: %v", err)
		}
		if preview.Version != 1 || len(preview.Files) != 3 || len(preview.Diff) != 15 {
			t.Fatalf("preview = version %d, %d files, %d diff entries", preview.Version, len(preview.Files), len(preview.Diff))
		}
		if count(t, db, "SELECT count(*) FROM configuration_change") != 0 {
			t.Fatalf("the preview recorded a change")
		}
		if count(t, db, "SELECT count(*) FROM operation") != 0 {
			t.Fatalf("the preview recorded an operation")
		}
		if count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", changeAction) != 0 {
			t.Fatalf("the preview recorded an audit row")
		}
	})
}

func TestARefusedValueLeavesNoPlanNoOperationAndNoAuditRow(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		outOfRange := zookeeperBaseline()
		outOfRange["clientPort"] = "70000"
		_, err := submitChange(t, service, "entry", outOfRange, nil)
		requireReason(t, refusalOf(t, err), configuration.ReasonValueOutOfRange)

		_, err = submitChange(t, service, "plan", zookeeperBaseline(), map[string]map[string]string{"zk2": {"initLimit": "0"}})
		requireReason(t, refusalOf(t, err), configuration.ReasonValueOutOfRange)

		for _, query := range []string{
			"SELECT count(*) FROM operation",
			"SELECT count(*) FROM target_intent",
			"SELECT count(*) FROM configuration_change",
			"SELECT count(*) FROM configuration_group",
		} {
			if count(t, db, query) != 0 {
				t.Fatalf("%s = %d, want nothing recorded", query, count(t, db, query))
			}
		}
		if count(t, db, "SELECT count(*) FROM management_audit WHERE action IN (?, 'operation_submit')", changeAction) != 0 {
			t.Fatalf("a refused value recorded an audit row")
		}
	})
}

func TestACrossFieldRefusalLeavesNoPlanNoOperationAndNoAuditRow(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		placeRole(t, db, map[string][]string{zkHostA: {"zk1", "zk2"}, zkHostB: {"zk3"}})

		_, err := submitChange(t, service, "cross-field", zookeeperBaseline(), nil)
		requireReason(t, refusalOf(t, err), configuration.ReasonValueRepeatedOnSharedHost)

		if count(t, db, "SELECT count(*) FROM operation") != 0 {
			t.Fatalf("a cross-field refusal recorded an operation")
		}
		if count(t, db, "SELECT count(*) FROM configuration_change") != 0 {
			t.Fatalf("a cross-field refusal recorded a change")
		}
	})
}

func refusalOf(t *testing.T, err error) *configuration.Refusal {
	t.Helper()

	if err == nil {
		t.Fatalf("no error, want a refusal")
	}
	refusal, ok := err.(*configuration.Refusal)
	if !ok {
		t.Fatalf("error = %v (%T), want a typed refusal", err, err)
	}
	return refusal
}
