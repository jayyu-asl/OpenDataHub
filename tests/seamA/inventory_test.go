package seama_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	clustersPath = "/api/v1/clusters"
	hostA        = "node-a.example.test"
	hostB        = "node-b.example.test"
	fingerprintA = "SHA256:first"
	fingerprintB = "SHA256:second"
)

func hostsPath(cluster string) string {
	return clustersPath + "/" + cluster + "/hosts"
}

func enrollmentTokensPath(cluster, hostID string) string {
	return hostsPath(cluster) + "/" + hostID + "/enrollment-tokens"
}

func TestInventoryIsScopedToTheClusterGrant(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))

		created := f.call(t, http.MethodPost, clustersPath, map[string]string{"name": clusterA}, administratorCSRF)
		if created.Status != http.StatusCreated || field(t, created, "name") != clusterA {
			t.Fatalf("create cluster = %d (%s)", created.Status, created.Raw)
		}
		duplicate := f.call(t, http.MethodPost, clustersPath, map[string]string{"name": clusterA}, administratorCSRF)
		requireRefusal(t, duplicate, http.StatusConflict, api.CodeConflict)

		host := f.call(t, http.MethodPost, hostsPath(clusterA), map[string]string{
			"dns_name":                 hostA,
			"ssh_host_key_fingerprint": fingerprintA,
		}, administratorCSRF)
		if host.Status != http.StatusCreated {
			t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
		}
		hostID := field(t, host, "host_id")
		if field(t, host, "state") != "inventory" {
			t.Fatalf("host state = %q", field(t, host, "state"))
		}

		issued := f.call(t, http.MethodPost, enrollmentTokensPath(clusterA, hostID), nil, administratorCSRF)
		if issued.Status != http.StatusCreated {
			t.Fatalf("issue token = %d (%s)", issued.Status, issued.Raw)
		}
		raw := field(t, issued, "token")
		tokenID := field(t, issued, "token_id")
		if raw == "" || tokenID == "" {
			t.Fatalf("token = %s", issued.Raw)
		}
		expiry := tokenExpiry(t, db, tokenID)
		if lifetime := expiry.Sub(tokenCreation(t, db, tokenID)); lifetime != 60*time.Minute {
			t.Fatalf("token lifetime = %v, want 60m", lifetime)
		}

		reissued := f.call(t, http.MethodPost, enrollmentTokensPath(clusterA, hostID), nil, administratorCSRF)
		if reissued.Status != http.StatusCreated {
			t.Fatalf("reissue = %d (%s)", reissued.Status, reissued.Raw)
		}
		if field(t, reissued, "token") == raw || field(t, reissued, "token_id") == tokenID {
			t.Fatal("reissue returned the same enrollment token")
		}
		if got := tokenExpiry(t, db, tokenID); !got.Equal(expiry) {
			t.Fatalf("the reissue moved the original expiry to %v, want %v", got, expiry)
		}

		listed := f.call(t, http.MethodGet, hostsPath(clusterA), nil, nil)
		if listed.Status != http.StatusOK {
			t.Fatalf("list hosts = %d (%s)", listed.Status, listed.Raw)
		}
		hosts, _ := listed.Body["hosts"].([]any)
		if len(hosts) != 1 {
			t.Fatalf("hosts = %s, want the created host", listed.Raw)
		}

		readerID := seedIdentity(t, db, "reader@example", readerPassword)
		seedGrant(t, db, readerID, clusterA, "read", "host")
		seedGrant(t, db, readerID, clusterA, "write", "host")
		reader := signIn(t, f, "reader@example", readerPassword)
		readerCSRF := csrf(field(t, reader, "csrf_token"))

		own := f.call(t, http.MethodPost, hostsPath(clusterA), map[string]string{
			"dns_name":                 hostB,
			"ssh_host_key_fingerprint": fingerprintB,
		}, readerCSRF)
		if own.Status != http.StatusCreated {
			t.Fatalf("scoped create in %s = %d (%s)", clusterA, own.Status, own.Raw)
		}
		foreign := f.call(t, http.MethodPost, hostsPath(clusterB), map[string]string{
			"dns_name":                 hostB,
			"ssh_host_key_fingerprint": fingerprintB,
		}, readerCSRF)
		requireRefusal(t, foreign, http.StatusForbidden, api.CodeForbidden)
		denial := requireLastAudit(t, auditChain(t, db), "deny")
		if denial.Scope != clusterB || denial.ObjectID != "createHost" || denial.Detail["code"] != api.CodeForbidden {
			t.Fatalf("cross-cluster denial = %+v", denial)
		}

		visible := f.call(t, http.MethodGet, clustersPath, nil, nil)
		if visible.Status != http.StatusOK {
			t.Fatalf("list clusters = %d (%s)", visible.Status, visible.Raw)
		}
		clusters, _ := visible.Body["clusters"].([]any)
		if len(clusters) != 1 {
			t.Fatalf("visible clusters = %s, want only %s", visible.Raw, clusterA)
		}
	})
}

func tokenCreation(t *testing.T, db *store.DB, tokenID string) time.Time {
	t.Helper()

	var created time.Time
	query := db.Rebind("SELECT created_at FROM enrollment_token WHERE token_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, tokenID).Scan(&created); err != nil {
		t.Fatalf("read the token creation: %v", err)
	}
	return created.UTC()
}

func tokenExpiry(t *testing.T, db *store.DB, tokenID string) time.Time {
	t.Helper()

	var expires time.Time
	query := db.Rebind("SELECT expires_at FROM enrollment_token WHERE token_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, tokenID).Scan(&expires); err != nil {
		t.Fatalf("read the token expiry: %v", err)
	}
	return expires.UTC()
}
