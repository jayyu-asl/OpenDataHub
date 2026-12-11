package seama_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const nativeSnippetAction = "configuration_native_snippet"

func nativeSnippetsPath() string {
	return configurationPath(configurationRole) + "/native"
}

func nativeSnippetPath(instance string, key string) string {
	return nativeSnippetsPath() + "/" + instance + "/" + key
}

func submitZookeeperBaseline(t *testing.T, f *fixture, key string, csrfToken string) {
	t.Helper()

	submitted := f.call(t, http.MethodPost, configurationChangesPath(configurationRole), map[string]any{
		"idempotency_key": key,
		"baseline":        zookeeperValues(),
		"overrides":       map[string]any{"zk2": map[string]any{"clientPort": "2182"}},
	}, csrf(csrfToken))
	if submitted.Status != http.StatusCreated {
		t.Fatalf("submit the baseline = %d (%s)", submitted.Status, submitted.Raw)
	}
}

func TestANativeSnippetIsAdmittedOneKeyAtATimeAndWinsInTheDiff(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newConfigurationFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))
		seedZookeeperCluster(t, f, field(t, administrator, "csrf_token"), [][]string{{"zk1"}, {"zk2"}, {"zk3"}})
		submitZookeeperBaseline(t, f, "native-baseline", field(t, administrator, "csrf_token"))

		added := f.call(t, http.MethodPost, nativeSnippetsPath(), map[string]any{
			"instance": "zk2",
			"key":      "clientPort",
			"value":    "2183",
		}, administratorCSRF)
		if added.Status != http.StatusCreated {
			t.Fatalf("add the native snippet = %d (%s)", added.Status, added.Raw)
		}
		if field(t, added, "layer") != "native" || field(t, added, "key") != "clientPort" || field(t, added, "instance") != "zk2" {
			t.Fatalf("added snippet = %s, want one key tagged native", added.Raw)
		}

		listed := f.call(t, http.MethodGet, nativeSnippetsPath(), nil, administratorCSRF)
		if listed.Status != http.StatusOK {
			t.Fatalf("list the native snippets = %d (%s)", listed.Status, listed.Raw)
		}
		snippets, _ := listed.Body["snippets"].([]any)
		if len(snippets) != 1 {
			t.Fatalf("listed snippets = %d, want 1", len(snippets))
		}
		only, _ := snippets[0].(map[string]any)
		if only["layer"] != "native" || only["actor"] != managerUsername {
			t.Fatalf("listed snippet = %v, want it tagged native and attributed", only)
		}

		previewed := f.call(t, http.MethodPost, configurationPreviewPath(configurationRole), map[string]any{
			"baseline":  zookeeperValues(),
			"overrides": map[string]any{"zk2": map[string]any{"clientPort": "2182"}},
		}, administratorCSRF)
		if previewed.Status != http.StatusOK {
			t.Fatalf("preview = %d (%s)", previewed.Status, previewed.Raw)
		}
		diff, _ := previewed.Body["diff"].([]any)
		if len(diff) != 1 {
			t.Fatalf("preview diff = %v, want the one native key", diff)
		}
		entry, _ := diff[0].(map[string]any)
		if entry["key"] != "clientPort" || entry["layer"] != "native" || entry["after"] != "2183" {
			t.Fatalf("diff entry = %v, want the native winner", entry)
		}
		if entry["baseline"] != "2181" || entry["override"] != "2182" || entry["native"] != "2183" {
			t.Fatalf("diff entry = %v, want the baseline, the override and the native snippet", entry)
		}

		row := requireLastAudit(t, auditChain(t, db), nativeSnippetAction)
		if row.Actor != managerUsername || row.ObjectType != nativeSnippetAction {
			t.Fatalf("audit row = %+v, want the native snippet attributed to its actor", row)
		}
		if row.Detail["layer"] != "native" || row.Detail["key"] != "clientPort" || row.Detail["instance"] != "zk2" {
			t.Fatalf("audit detail = %v, want the native provenance", row.Detail)
		}
		if _, stored := row.Detail["value"]; stored {
			t.Fatalf("audit detail = %v, want no value, only its digest", row.Detail)
		}
		if digest, _ := row.Detail["value_digest"].(string); digest == "" {
			t.Fatalf("audit detail = %v, want the value digest", row.Detail)
		}
		if countRows(t, db, "SELECT count(*) FROM bundle_activation") != 0 {
			t.Fatalf("a native snippet touched the bundle")
		}

		removed := f.call(t, http.MethodDelete, nativeSnippetPath("zk2", "clientPort"), nil, administratorCSRF)
		if removed.Status != http.StatusOK {
			t.Fatalf("remove the native snippet = %d (%s)", removed.Status, removed.Raw)
		}
		if countRows(t, db, "SELECT count(*) FROM configuration_native_snippet") != 0 {
			t.Fatalf("the native snippet was not removed")
		}
	})
}

func TestANativeSnippetCannotCarryAWholeFileOrAnInvalidValue(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newConfigurationFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))
		seedZookeeperCluster(t, f, field(t, administrator, "csrf_token"), [][]string{{"zk1"}, {"zk2"}, {"zk3"}})

		for _, body := range []map[string]any{
			{"instance": "zk2", "key": "clientPort", "value": "clientPort=2181\ntickTime=2000"},
			{"instance": "zk2", "key": "clientPort", "contents": "clientPort=2181\ntickTime=2000"},
			{"instance": "zk2", "key": "clientPort", "file": "/etc/zookeeper/zoo.cfg"},
		} {
			pasted := f.call(t, http.MethodPost, nativeSnippetsPath(), body, administratorCSRF)
			requireRefusal(t, pasted, http.StatusBadRequest, "invalid_request")
			_, params := refusal(t, pasted)
			if params["reason"] != "whole_file_not_admitted" || params["field"] == "" {
				t.Fatalf("refusal params = %v, want the whole-file reason naming the field", params)
			}
		}

		impossible := f.call(t, http.MethodPost, nativeSnippetsPath(), map[string]any{
			"instance": "zk2",
			"key":      "clientPort",
			"value":    "70000",
		}, administratorCSRF)
		requireRefusal(t, impossible, http.StatusBadRequest, "invalid_request")
		_, params := refusal(t, impossible)
		if params["reason"] != "value_out_of_range" || params["field"] != "clientPort" || params["layer"] != "native" {
			t.Fatalf("refusal params = %v, want the invalid port named as native", params)
		}

		for _, query := range []string{
			"SELECT count(*) FROM configuration_native_snippet",
			"SELECT count(*) FROM configuration_change",
			"SELECT count(*) FROM operation",
		} {
			if countRows(t, db, query) != 0 {
				t.Fatalf("%s = %d, want nothing recorded", query, countRows(t, db, query))
			}
		}
		if countRows(t, db, "SELECT count(*) FROM management_audit WHERE action = '"+nativeSnippetAction+"'") != 0 {
			t.Fatalf("a refused native snippet recorded an audit row")
		}
	})
}

func TestASubmittedNativeSnippetIsRecordedInTheVersionedChange(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newConfigurationFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))
		seedZookeeperCluster(t, f, field(t, administrator, "csrf_token"), [][]string{{"zk1"}, {"zk2"}, {"zk3"}})
		submitZookeeperBaseline(t, f, "native-versioned", field(t, administrator, "csrf_token"))

		added := f.call(t, http.MethodPost, nativeSnippetsPath(), map[string]any{
			"instance": "zk2",
			"key":      "clientPort",
			"value":    "2183",
		}, administratorCSRF)
		if added.Status != http.StatusCreated {
			t.Fatalf("add the native snippet = %d (%s)", added.Status, added.Raw)
		}

		submitted := f.call(t, http.MethodPost, configurationChangesPath(configurationRole), map[string]any{
			"idempotency_key": "native-second",
			"baseline":        zookeeperValues(),
			"overrides":       map[string]any{"zk2": map[string]any{"clientPort": "2182"}},
		}, administratorCSRF)
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit the change carrying the snippet = %d (%s)", submitted.Status, submitted.Raw)
		}
		version, _ := submitted.Body["version"].(float64)
		if int(version) != 2 {
			t.Fatalf("change version = %v, want 2", submitted.Body["version"])
		}

		read := f.call(t, http.MethodGet, configurationChangePath(configurationRole, strconv.Itoa(int(version))), nil, administratorCSRF)
		if read.Status != http.StatusOK {
			t.Fatalf("read the change = %d (%s)", read.Status, read.Raw)
		}
		diff, _ := read.Body["diff"].([]any)
		if len(diff) != 1 {
			t.Fatalf("recorded diff = %v, want the one native key", diff)
		}
		entry, _ := diff[0].(map[string]any)
		if entry["layer"] != "native" || entry["native"] != "2183" || entry["override"] != "2182" {
			t.Fatalf("recorded diff entry = %v, want the native winner over the override", entry)
		}

		instances, _ := read.Body["instances"].([]any)
		found := false
		for _, candidate := range instances {
			instance, _ := candidate.(map[string]any)
			if instance["instance"] != "zk2" {
				continue
			}
			layers, _ := instance["layers"].(map[string]any)
			values, _ := instance["values"].(map[string]any)
			if layers["clientPort"] != "native" || values["clientPort"] != "2183" {
				t.Fatalf("recorded zk2 = %v, want the native value", instance)
			}
			found = true
		}
		if !found {
			t.Fatalf("the recorded change carries no zk2 instance: %s", read.Raw)
		}
	})
}
