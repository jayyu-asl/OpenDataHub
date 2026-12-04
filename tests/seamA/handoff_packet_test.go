package seama_test

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/handoff"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const handoffPacketPath = "/api/v1/clusters/{cluster}/handoff-packet"

func clusterHandoffPacketPath(cluster string) string {
	return "/api/v1/clusters/" + cluster + "/handoff-packet"
}

func handoffBundles() map[string]map[string]string {
	return map[string]map[string]string{
		"hadoop":      {"bin/hdfs": hdfsBinary, "bin/yarn": "#!/bin/sh\necho yarn\n", "systemd/odh-namenode-nn1.service": "[Unit]\n"},
		"zookeeper":   {"bin/zkServer.sh": "#!/bin/sh\necho zk\n"},
		"hive":        {"bin/hive": "#!/bin/sh\necho hive\n"},
		"ranger":      {"bin/ranger-admin": "#!/bin/sh\necho ranger\n"},
		"trino":       {"bin/trino": "#!/bin/sh\necho trino\n"},
		"airflow":     {"bin/airflow": "#!/bin/sh\necho airflow\n"},
		"odh-manager": {"bin/odh-manager": "#!/bin/sh\necho manager\n"},
		"odh-agent":   {"bin/odh-agent": "#!/bin/sh\necho agent\n"},
	}
}

type handoffEnvironment struct {
	*fixture
	host     *roleHost
	manifest rolemanifest.Manifest
	emitted  privilege.Emitted
	pinned   distribution.Manifest
}

func newHandoffEnvironment(t *testing.T, db *store.DB) *handoffEnvironment {
	t.Helper()

	manifest, roleSource, schemaSource := deliverySources(t)

	mediaRoot := t.TempDir()
	verification, pinned := signedTestDistribution(t, mediaRoot, handoffBundles(), documentPins(t, roleSource, schemaSource))
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}

	key := writePrincipalKey(t)
	host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))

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
	derivation := privilege.NewDerivation(manifest)
	preflight, err := privilegepreflight.New(privilegepreflight.Options{DB: db, Manifest: manifest, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the privilege preflight service: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{}, Derivation: derivation, Privileges: preflight})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: holdingEpoch{}, Attempts: attempts, Derivation: derivation})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}

	_, port, err := net.SplitHostPort(host.address)
	if err != nil {
		t.Fatalf("split the host address: %v", err)
	}
	number := 0
	if _, err := fmt.Sscanf(port, "%d", &number); err != nil {
		t.Fatalf("read the host port: %v", err)
	}

	rolePreparation, err := roleprep.New(roleprep.Options{
		DB:         db,
		Epoch:      holdingEpoch{},
		Inventory:  inventoryService,
		Attempts:   attempts,
		Operations: operations,
		Manifest:   manifest,
		Emitted:    emitted,
		SSHKeyPath: key,
		Port:       number,
	})
	if err != nil {
		t.Fatalf("build the role preparation service: %v", err)
	}
	deliveryService, err := delivery.New(delivery.Options{
		DB:                 db,
		Epoch:              holdingEpoch{},
		Inventory:          inventoryService,
		Attempts:           attempts,
		Operations:         operations,
		Manifest:           manifest,
		Emitted:            emitted,
		Verification:       verification,
		MediaRoot:          mediaRoot,
		RoleManifest:       roleSource,
		RoleManifestSchema: schemaSource,
		SSHKeyPath:         key,
		Port:               number,
	})
	if err != nil {
		t.Fatalf("build the delivery service: %v", err)
	}
	packet, err := handoff.New(handoff.Options{
		DB:        db,
		Manifest:  manifest,
		Emitted:   emitted,
		Pinned:    pinned,
		Inventory: inventoryService,
		Preflight: preflight,
		DataPaths: rolePreparation,
		Delivery:  deliveryService,
	})
	if err != nil {
		t.Fatalf("build the handoff service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		Preflight: preflight,
		RolePrep:  rolePreparation,
		Delivery:  deliveryService,
		Handoff:   packet,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &handoffEnvironment{
		fixture:  &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts},
		host:     host,
		manifest: manifest,
		emitted:  emitted,
		pinned:   pinned,
	}
}

func seedHandoffHost(t *testing.T, env *handoffEnvironment, token, dnsName string, roles ...map[string]any) string {
	t.Helper()

	cluster := submit(t, env.fixture, token, clustersPath, map[string]any{"name": clusterA})
	if cluster.Status != http.StatusCreated {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	body := map[string]any{
		"dns_name":                 dnsName,
		"ssh_host_key_fingerprint": env.host.fingerprint,
	}
	if len(roles) > 0 {
		body["intended_roles"] = roles
	}
	host := submit(t, env.fixture, token, hostsPath(clusterA), body)
	if host.Status != http.StatusCreated {
		t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
	}
	return field(t, host, "host_id")
}

func readPacket(t *testing.T, env *handoffEnvironment, token string) map[string]any {
	t.Helper()

	response := read(t, env.fixture, token, clusterHandoffPacketPath(clusterA))
	if response.Status != http.StatusOK {
		t.Fatalf("read the handoff packet = %d (%s)", response.Status, response.Raw)
	}
	return response.Body
}

func ledgerRow(t *testing.T, packet map[string]any, host, role, instance string) map[string]any {
	t.Helper()

	for _, item := range items(t, object(t, packet["ledger"])["roles"]) {
		row := object(t, item)
		if row["host"] == host && row["role"] == role && row["instance"] == instance {
			return row
		}
	}
	t.Fatalf("the ledger carries no row for %s on %s: %v", role, host, packet["ledger"])
	return nil
}

func declaredPath(t *testing.T, row map[string]any, path string) map[string]any {
	t.Helper()

	for _, item := range items(t, row["paths"]) {
		declared := object(t, item)
		if declared["path"] == path {
			return declared
		}
	}
	t.Fatalf("the row carries no declared path %s: %v", path, row["paths"])
	return nil
}

func TestThePacketCarriesTheAccountHomeLoginAndPathLedgerOfEveryPlacedRole(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		env := newHandoffEnvironment(t, db)
		token := operatorToken(t, env.fixture)
		hostID := seedHandoffHost(t, env, token, "localhost",
			roleReference("namenode", "nn1"),
			roleReference("datanode", "dn7"),
			roleReference("manager", ""),
		)
		env.host.mount(fakeMount{target: "/data", source: "/dev/sdb1", fstype: "xfs", availableKB: 40960000})
		env.host.directory("/data/odh/" + clusterA + "-namenode-nn1")
		confirmed := putRoleDataPath(t, &rolePreparationFixture{fixture: env.fixture, host: env.host}, token, hostID, map[string]any{
			"role":     "namenode",
			"instance": "nn1",
			"path":     "/data/odh/" + clusterA + "-namenode-nn1",
		})
		if confirmed.Status != http.StatusOK {
			t.Fatalf("confirm the data path = %d (%s)", confirmed.Status, confirmed.Raw)
		}

		packet := readPacket(t, env, token)
		roles := items(t, object(t, packet["ledger"])["roles"])
		if len(roles) != 3 {
			t.Fatalf("the ledger carries %d rows, want one per placed role instance: %v", len(roles), packet["ledger"])
		}

		namenode := ledgerRow(t, packet, "localhost", "namenode", "nn1")
		if namenode["account"] != "odh-hdfs" || namenode["group"] != "odh-hdfs" {
			t.Fatalf("the namenode account = %v", namenode)
		}
		if namenode["home"] != "/var/lib/odh-hdfs" || namenode["home_required"] != true {
			t.Fatalf("the namenode home = %v", namenode)
		}
		if namenode["login_shell"] != "/sbin/nologin" {
			t.Fatalf("the namenode login shell = %v", namenode["login_shell"])
		}
		if namenode["role_instance_id"] != clusterA+"-namenode-nn1" || namenode["unit"] != "odh-namenode-nn1.service" {
			t.Fatalf("the namenode instance = %v", namenode)
		}

		state := declaredPath(t, namenode, "/var/lib/odh/roles/"+clusterA+"-namenode-nn1")
		if state["mode"] != "0750" || state["owner"] != "odh-hdfs" || state["group"] != "odh-hdfs" {
			t.Fatalf("the declared state path = %v", state)
		}
		configuration := declaredPath(t, namenode, "/etc/odh/roles/"+clusterA+"-namenode-nn1")
		if configuration["mode"] != "0755" || configuration["owner"] != "root" || configuration["group"] != "root" {
			t.Fatalf("the declared configuration path = %v", configuration)
		}
		logs := declaredPath(t, namenode, "/var/log/odh/roles/"+clusterA+"-namenode-nn1")
		if logs["mode"] != "0750" || logs["owner"] != "odh-hdfs" {
			t.Fatalf("the declared log path = %v", logs)
		}

		dataPath := object(t, namenode["data_path"])
		if dataPath["path"] != "/data/odh/"+clusterA+"-namenode-nn1" || dataPath["mount_point"] != "/data" {
			t.Fatalf("the confirmed data path = %v", dataPath)
		}
		if dataPath["system_disk"] != false || dataPath["confirmed_by"] == "" {
			t.Fatalf("the confirmed data path carries no attribution: %v", dataPath)
		}

		datanode := ledgerRow(t, packet, "localhost", "datanode", "dn7")
		if datanode["account"] != "odh-hdfs" || datanode["unit"] != "odh-datanode-dn7.service" {
			t.Fatalf("the variable-count row = %v", datanode)
		}
		if datanode["data_path"] != nil {
			t.Fatalf("a role with no confirmed data path carries one: %v", datanode["data_path"])
		}

		manager := ledgerRow(t, packet, "localhost", "manager", "")
		if manager["account"] != "odh-manager" || manager["authority"] != rolemanifest.AuthorityManagement {
			t.Fatalf("the management row = %v", manager)
		}
		if manager["home"] != "/var/lib/odh-manager" || manager["login_shell"] != "/sbin/nologin" {
			t.Fatalf("the management row carries no principal home: %v", manager)
		}
		staging := declaredPath(t, manager, "/var/lib/odh-manager/bootstrap")
		if staging["mode"] != "0700" || staging["owner"] != "odh-manager" || staging["group"] != "odh-manager" {
			t.Fatalf("the staging directory = %v", staging)
		}
		declared := declaredPath(t, manager, "/var/lib/odh/manager")
		if declared["mode"] != "0750" || declared["owner"] != "odh-manager" {
			t.Fatalf("the declared management path = %v", declared)
		}
	})
}
