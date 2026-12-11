package seama_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	renamedComponentHostName       = "synthetic-host-renamed.example"
	renamedConfigurationHostName   = "b-renamed.zookeeper.example.test"
	configurationStateHostKey      = "host"
	roleInstanceStateDefinitionKey = "definition"
)

func componentStatePath(cluster, hostID, service, role, instance string) string {
	return hostsPath(cluster) + "/" + hostID + "/components/" + service + "/roles/" + role + "/instances/" + instance + "/state"
}

func configurationStatesPath(role string) string {
	return configurationPath(role) + "/states"
}

func renameHost(t *testing.T, db *store.DB, hostID, dnsName string) {
	t.Helper()

	if _, err := db.SQL().ExecContext(context.Background(), db.Rebind("UPDATE host SET dns_name = ? WHERE host_id = ?"), dnsName, hostID); err != nil {
		t.Fatalf("rename the host %s to %s: %v", hostID, dnsName, err)
	}
}

func readRoleInstanceState(t *testing.T, f *componentFixture, token, hostID string) map[string]any {
	t.Helper()

	response := read(t, f.fixture, token, componentStatePath(clusterA, hostID, componentService, componentRole, componentInstance))
	if response.Status != http.StatusOK {
		t.Fatalf("read the role instance state = %d (%s)", response.Status, response.Raw)
	}
	return response.Body
}

func configurationHostOf(t *testing.T, f *fixture, headers map[string]string, instance string) string {
	t.Helper()

	states := f.call(t, http.MethodGet, configurationStatesPath(configurationRole), nil, headers)
	if states.Status != http.StatusOK {
		t.Fatalf("read the configuration states = %d (%s)", states.Status, states.Raw)
	}
	declared, _ := states.Body["instances"].([]any)
	for _, item := range declared {
		placed, _ := item.(map[string]any)
		if placed["instance"] != instance {
			continue
		}
		host, _ := placed[configurationStateHostKey].(string)
		return host
	}
	t.Fatalf("the configuration states carry no instance %q: %s", instance, states.Raw)
	return ""
}

func hostIDByName(t *testing.T, f *fixture, headers map[string]string, dnsName string) string {
	t.Helper()

	listed := f.call(t, http.MethodGet, hostsPath(clusterA), nil, headers)
	if listed.Status != http.StatusOK {
		t.Fatalf("list the hosts = %d (%s)", listed.Status, listed.Raw)
	}
	declared, _ := listed.Body["hosts"].([]any)
	for _, item := range declared {
		host, _ := item.(map[string]any)
		if host["dns_name"] != dnsName {
			continue
		}
		hostID, _ := host["host_id"].(string)
		return hostID
	}
	t.Fatalf("the inventory carries no host named %q: %s", dnsName, listed.Raw)
	return ""
}

func TestARenamedHostKeepsItsRoleInstanceStateAndTheStateNamesItsDefinition(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newComponentFixture(t, db)
		token := operatorToken(t, f.fixture)
		hostID := seedComponentHost(t, f, token)

		submitted := submitComponentOperation(t, f, token, hostID, "component-state-1", adapter.OperationInstall)
		if submitted.Status != http.StatusAccepted {
			t.Fatalf("submit = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := submittedOperationID(t, submitted)
		runComponentOperation(t, f, token, hostID, operationID)

		placed := readRoleInstanceState(t, f, token, hostID)
		if definition := stringField(t, placed, roleInstanceStateDefinitionKey); definition != componentService {
			t.Fatalf("definition = %q, want the Component Definition the state belongs to", definition)
		}
		if _, named := placed["service"]; named {
			t.Fatalf("the state still names a service: %v", placed)
		}
		if host := stringField(t, placed, configurationStateHostKey); host != componentHostName {
			t.Fatalf("host = %q, want %q", host, componentHostName)
		}
		observed := stringField(t, placed, "observed_state")
		if digest := stringField(t, placed, "evidence_digest"); !observation.DigestValid(digest) {
			t.Fatalf("evidence digest = %q, want the adapter's sha256", digest)
		}

		renameHost(t, db, hostID, renamedComponentHostName)

		renamed := readRoleInstanceState(t, f, token, hostID)
		if host := stringField(t, renamed, configurationStateHostKey); host != renamedComponentHostName {
			t.Fatalf("host after the rename = %q, want the host's current DNS name", host)
		}
		if renamed["observed_state"] != observed {
			t.Fatalf("observed state after the rename = %v, want the state the host kept", renamed["observed_state"])
		}
		if definition := stringField(t, renamed, roleInstanceStateDefinitionKey); definition != componentService {
			t.Fatalf("definition after the rename = %q, want %q", definition, componentService)
		}
	})
}

func TestARenamedHostKeepsItsConfigurationStateAndItsNativeSnippet(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newConfigurationFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))
		seedZookeeperCluster(t, f, field(t, administrator, "csrf_token"), [][]string{{"zk1"}, {"zk2"}, {"zk3"}})
		submitZookeeperBaseline(t, f, "host-identity-baseline", field(t, administrator, "csrf_token"))

		added := f.call(t, http.MethodPost, nativeSnippetsPath(), map[string]any{
			"instance": "zk2",
			"key":      "clientPort",
			"value":    "2183",
		}, administratorCSRF)
		if added.Status != http.StatusCreated {
			t.Fatalf("add the native snippet = %d (%s)", added.Status, added.Raw)
		}

		placedHost := configurationHostOf(t, f, administratorCSRF, "zk2")
		if placedHost != hostName(1) {
			t.Fatalf("zk2 is placed on %q, want %q", placedHost, hostName(1))
		}

		renameHost(t, db, hostIDByName(t, f, administratorCSRF, placedHost), renamedConfigurationHostName)

		if host := configurationHostOf(t, f, administratorCSRF, "zk2"); host != renamedConfigurationHostName {
			t.Fatalf("zk2 after the rename is placed on %q, want the host's current DNS name", host)
		}
		if other := configurationHostOf(t, f, administratorCSRF, "zk1"); other != hostName(0) {
			t.Fatalf("zk1 is placed on %q, want the host nobody renamed %q", other, hostName(0))
		}
		listed := f.call(t, http.MethodGet, nativeSnippetsPath(), nil, administratorCSRF)
		if listed.Status != http.StatusOK {
			t.Fatalf("list the native snippets = %d (%s)", listed.Status, listed.Raw)
		}
		snippets, _ := listed.Body["snippets"].([]any)
		if len(snippets) != 1 {
			t.Fatalf("listed snippets = %d, want the key the host kept", len(snippets))
		}
		only, _ := snippets[0].(map[string]any)
		if only[configurationStateHostKey] != renamedConfigurationHostName {
			t.Fatalf("listed snippet = %v, want it resolved to the host's current DNS name", only)
		}
		if only["instance"] != "zk2" || only["key"] != "clientPort" {
			t.Fatalf("listed snippet = %v, want the key the operator recorded", only)
		}
	})
}
