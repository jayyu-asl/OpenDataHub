package seama_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/cli"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func intendedRole(role string, instance string) map[string]any {
	return map[string]any{"role": role, "instance": instance}
}

func rolePairs(t *testing.T, value any) []string {
	t.Helper()

	list, ok := value.([]any)
	if !ok {
		t.Fatalf("intended roles = %v, want a list", value)
	}
	pairs := make([]string, 0, len(list))
	for _, item := range list {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("intended role %v is not an object", item)
		}
		role, _ := entry["role"].(string)
		instance, _ := entry["instance"].(string)
		pairs = append(pairs, role+"/"+instance)
	}
	return pairs
}

func TestAHostCarriesItsIntendedRolesThroughTheApi(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))

		created := f.call(t, http.MethodPost, clustersPath, map[string]string{"name": clusterA}, administratorCSRF)
		if created.Status != http.StatusCreated {
			t.Fatalf("create cluster = %d (%s)", created.Status, created.Raw)
		}

		host := f.call(t, http.MethodPost, hostsPath(clusterA), map[string]any{
			"dns_name":                 hostA,
			"ssh_host_key_fingerprint": fingerprintA,
			"intended_roles": []any{
				intendedRole("namenode", "nn1"),
				intendedRole("datanode", "dn7"),
			},
		}, administratorCSRF)
		if host.Status != http.StatusCreated {
			t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
		}
		if got := rolePairs(t, host.Body["intended_roles"]); len(got) != 2 || got[0] != "datanode/dn7" || got[1] != "namenode/nn1" {
			t.Fatalf("created intended roles = %v", got)
		}

		listed := f.call(t, http.MethodGet, hostsPath(clusterA), nil, nil)
		if listed.Status != http.StatusOK {
			t.Fatalf("list hosts = %d (%s)", listed.Status, listed.Raw)
		}
		hosts, _ := listed.Body["hosts"].([]any)
		if len(hosts) != 1 {
			t.Fatalf("hosts = %s, want the created host", listed.Raw)
		}
		read, _ := hosts[0].(map[string]any)
		if got := rolePairs(t, read["intended_roles"]); len(got) != 2 || got[0] != "datanode/dn7" || got[1] != "namenode/nn1" {
			t.Fatalf("read intended roles = %v", got)
		}

		row := requireLastAudit(t, auditChain(t, db), "inventory_host_create")
		recorded, ok := row.Detail["intended_roles"].([]any)
		if !ok || len(recorded) != 2 {
			t.Fatalf("audit detail = %s, want the two intended roles", detailText(t, row))
		}
	})
}

func TestTheCommandLineCreatesAndReadsAHostWithItsIntendedRoles(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)
		token := mintToken(t, f, managerUsername, managerPassword, "inventory-cli")

		body, err := json.Marshal(map[string]any{
			"dns_name":                 hostB,
			"ssh_host_key_fingerprint": fingerprintB,
			"intended_roles": []any{
				intendedRole("resourcemanager", "rm1"),
				intendedRole("manager", ""),
			},
		})
		if err != nil {
			t.Fatalf("encode the host: %v", err)
		}

		createOut := &bytes.Buffer{}
		createErr := &bytes.Buffer{}
		if err := cli.Execute([]string{
			"createCluster",
			"--body", `{"name":"` + clusterA + `"}`,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, createOut, createErr); err != nil {
			t.Fatalf("createCluster: %v (%s)", err, createErr.String())
		}

		hostOut := &bytes.Buffer{}
		hostErr := &bytes.Buffer{}
		if err := cli.Execute([]string{
			"createHost",
			"--cluster", clusterA,
			"--body", string(body),
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, hostOut, hostErr); err != nil {
			t.Fatalf("createHost: %v (%s)", err, hostErr.String())
		}
		var created struct {
			HostID        string `json:"host_id"`
			IntendedRoles []struct {
				Role     string `json:"role"`
				Instance string `json:"instance"`
			} `json:"intended_roles"`
		}
		if err := json.Unmarshal(hostOut.Bytes(), &created); err != nil {
			t.Fatalf("createHost output %q is not JSON: %v", hostOut.String(), err)
		}
		if created.HostID == "" || len(created.IntendedRoles) != 2 {
			t.Fatalf("createHost output = %s", hostOut.String())
		}

		listOut := &bytes.Buffer{}
		listErr := &bytes.Buffer{}
		if err := cli.Execute([]string{
			"listHosts",
			"--cluster", clusterA,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, listOut, listErr); err != nil {
			t.Fatalf("listHosts: %v (%s)", err, listErr.String())
		}
		var listed struct {
			Hosts []struct {
				HostID        string `json:"host_id"`
				IntendedRoles []struct {
					Role     string `json:"role"`
					Instance string `json:"instance"`
				} `json:"intended_roles"`
			} `json:"hosts"`
		}
		if err := json.Unmarshal(listOut.Bytes(), &listed); err != nil {
			t.Fatalf("listHosts output %q is not JSON: %v", listOut.String(), err)
		}
		if len(listed.Hosts) != 1 || listed.Hosts[0].HostID != created.HostID {
			t.Fatalf("listHosts output = %s", listOut.String())
		}
		roles := listed.Hosts[0].IntendedRoles
		if len(roles) != 2 || roles[0].Role != "manager" || roles[0].Instance != "" || roles[1].Role != "resourcemanager" || roles[1].Instance != "rm1" {
			t.Fatalf("read intended roles = %s", listOut.String())
		}
	})
}
