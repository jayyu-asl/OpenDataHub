package seama_test

import (
	"context"
	"database/sql"
	"net/http"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/pki"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func revocationPath(cluster, hostID string) string {
	return hostsPath(cluster) + "/" + hostID + "/revocation"
}

func TestRevocationRemovesTheHostAndItsCertificatesFromTheAuthorizationSet(t *testing.T) {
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
		host := f.call(t, http.MethodPost, hostsPath(clusterA), map[string]string{
			"dns_name":                 hostA,
			"ssh_host_key_fingerprint": fingerprintA,
		}, administratorCSRF)
		if host.Status != http.StatusCreated {
			t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
		}
		hostID := field(t, host, "host_id")
		seedEnrolledCertificate(t, db, hostID, "agent-revoked", "11", 1)

		revoked := f.call(t, http.MethodPost, revocationPath(clusterA, hostID), nil, administratorCSRF)
		if revoked.Status != http.StatusOK {
			t.Fatalf("revoke = %d (%s)", revoked.Status, revoked.Raw)
		}
		if field(t, revoked, "state") != inventory.StateRevoked {
			t.Fatalf("revocation state = %q (%s)", field(t, revoked, "state"), revoked.Raw)
		}
		if already, _ := revoked.Body["already_revoked"].(bool); already {
			t.Fatalf("the first revocation reported an earlier one: %s", revoked.Raw)
		}

		if got := hostState(t, db, hostID); got != inventory.StateRevoked {
			t.Fatalf("host state = %q, want revoked", got)
		}
		if !revokedAt(t, db, hostID).Valid {
			t.Fatal("the host carries no revoked_at")
		}
		if !certificateRevokedAt(t, db, "11").Valid {
			t.Fatal("the host certificate carries no revoked_at")
		}
		if got := requireLastAudit(t, auditChain(t, db), "host_revoke"); got.ObjectID != hostID || got.Scope != clusterA {
			t.Fatalf("host_revoke audit = %+v", got)
		}

		first := revokedAt(t, db, hostID)
		repeat := f.call(t, http.MethodPost, revocationPath(clusterA, hostID), nil, administratorCSRF)
		if repeat.Status != http.StatusOK {
			t.Fatalf("repeated revocation = %d (%s)", repeat.Status, repeat.Raw)
		}
		if already, _ := repeat.Body["already_revoked"].(bool); !already {
			t.Fatalf("the repeated revocation did not report itself: %s", repeat.Raw)
		}
		if moved := revokedAt(t, db, hostID); !moved.Time.Equal(first.Time) {
			t.Fatalf("the repeated revocation moved the time to %v, want %v", moved.Time, first.Time)
		}

		missing := f.call(t, http.MethodPost, revocationPath(clusterA, "host-absent"), nil, administratorCSRF)
		requireRefusal(t, missing, http.StatusNotFound, api.CodeNotFound)

		readerID := seedIdentity(t, db, "reader@example", readerPassword)
		seedGrant(t, db, readerID, clusterA, "read", "host")
		reader := signIn(t, f, "reader@example", readerPassword)
		forbidden := f.call(t, http.MethodPost, revocationPath(clusterA, hostID), nil, csrf(field(t, reader, "csrf_token")))
		requireRefusal(t, forbidden, http.StatusForbidden, api.CodeForbidden)
	})
}

func TestThereIsNoRevocationFetchRoute(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		bootstrapAdministrator(t, f)
		administrator := signIn(t, f, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))

		for _, path := range []string{"/api/v1/crl", "/api/v1/ocsp", "/api/v1/clusters/" + clusterA + "/crl"} {
			response := f.call(t, http.MethodGet, path, nil, administratorCSRF)
			requireRefusal(t, response, http.StatusNotFound, api.CodeNotFound)
		}
	})
}

func TestTheHostListingCarriesTheCertificateLifecycleState(t *testing.T) {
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

		now := databaseClock(t, db)
		cases := []struct {
			dnsName   string
			serial    string
			notBefore time.Time
			notAfter  time.Time
			state     string
		}{
			{dnsName: "ok.example.test", serial: "21", notBefore: now.Add(-time.Hour), notAfter: now.Add(29 * 24 * time.Hour), state: pki.StateOK},
			{dnsName: "due.example.test", serial: "22", notBefore: now.Add(-21 * 24 * time.Hour), notAfter: now.Add(9 * 24 * time.Hour), state: pki.StateRenewalDue},
			{dnsName: "warning.example.test", serial: "23", notBefore: now.Add(-25 * 24 * time.Hour), notAfter: now.Add(5 * 24 * time.Hour), state: pki.StateWarning},
			{dnsName: "expired.example.test", serial: "24", notBefore: now.Add(-31 * 24 * time.Hour), notAfter: now.Add(-24 * time.Hour), state: pki.StateExpired},
		}
		for index, tc := range cases {
			host := f.call(t, http.MethodPost, hostsPath(clusterA), map[string]string{
				"dns_name":                 tc.dnsName,
				"ssh_host_key_fingerprint": fingerprintA,
			}, administratorCSRF)
			if host.Status != http.StatusCreated {
				t.Fatalf("create host %s = %d (%s)", tc.dnsName, host.Status, host.Raw)
			}
			seedCertificate(t, db, field(t, host, "host_id"), "agent-"+tc.serial, tc.serial, index+1, tc.notBefore, tc.notAfter)
		}

		listed := f.call(t, http.MethodGet, hostsPath(clusterA), nil, nil)
		if listed.Status != http.StatusOK {
			t.Fatalf("list hosts = %d (%s)", listed.Status, listed.Raw)
		}
		hosts, _ := listed.Body["hosts"].([]any)
		if len(hosts) != len(cases) {
			t.Fatalf("hosts = %d, want %d (%s)", len(hosts), len(cases), listed.Raw)
		}

		byDNS := map[string]map[string]any{}
		for _, entry := range hosts {
			host, _ := entry.(map[string]any)
			byDNS[host["dns_name"].(string)] = host
		}
		for index, tc := range cases {
			host := byDNS[tc.dnsName]
			if host == nil {
				t.Fatalf("the listing carries no %s", tc.dnsName)
			}
			certificate, ok := host["certificate"].(map[string]any)
			if !ok {
				t.Fatalf("%s carries no certificate: %v", tc.dnsName, host)
			}
			if certificate["serial"] != tc.serial {
				t.Fatalf("%s serial = %v, want %s", tc.dnsName, certificate["serial"], tc.serial)
			}
			if generation, _ := certificate["generation"].(float64); int(generation) != index+1 {
				t.Fatalf("%s generation = %v, want %d", tc.dnsName, certificate["generation"], index+1)
			}
			if certificate["state"] != tc.state {
				t.Fatalf("%s state = %v, want %s", tc.dnsName, certificate["state"], tc.state)
			}
			if want := pki.RenewalDueAt(tc.notBefore, tc.notAfter).Format(time.RFC3339Nano); certificate["renewal_due_at"] != want {
				t.Fatalf("%s renewal_due_at = %v, want %s", tc.dnsName, certificate["renewal_due_at"], want)
			}
			if want := tc.notAfter.UTC().Format(time.RFC3339Nano); certificate["not_after"] != want {
				t.Fatalf("%s not_after = %v, want %s", tc.dnsName, certificate["not_after"], want)
			}
		}
	})
}

func seedEnrolledCertificate(t *testing.T, db *store.DB, hostID, agentID, serial string, generation int) {
	t.Helper()

	now := databaseClock(t, db)
	seedCertificate(t, db, hostID, agentID, serial, generation, now.Add(-time.Hour), now.Add(29*24*time.Hour))
}

func seedCertificate(t *testing.T, db *store.DB, hostID, agentID, serial string, generation int, notBefore, notAfter time.Time) {
	t.Helper()

	query := db.Rebind("UPDATE host SET state = 'enrolled', agent_id = ?, enrolled_at = CURRENT_TIMESTAMP(6) WHERE host_id = ?")
	execute(t, db, query, agentID, hostID)
	insert := db.Rebind("INSERT INTO agent_certificate (serial, host_id, agent_id, role, generation, not_before, not_after) VALUES (?, ?, ?, 'client', ?, ?, ?)")
	execute(t, db, insert, serial, hostID, agentID, generation, notBefore.UTC(), notAfter.UTC())
}

func databaseClock(t *testing.T, db *store.DB) time.Time {
	t.Helper()

	now, err := db.Now(context.Background())
	if err != nil {
		t.Fatalf("read the database clock: %v", err)
	}
	return now
}

func hostState(t *testing.T, db *store.DB, hostID string) string {
	t.Helper()

	var state string
	query := db.Rebind("SELECT state FROM host WHERE host_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, hostID).Scan(&state); err != nil {
		t.Fatalf("read the host state: %v", err)
	}
	return state
}

func revokedAt(t *testing.T, db *store.DB, hostID string) sql.NullTime {
	t.Helper()

	var revoked sql.NullTime
	query := db.Rebind("SELECT revoked_at FROM host WHERE host_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, hostID).Scan(&revoked); err != nil {
		t.Fatalf("read the host revocation: %v", err)
	}
	return revoked
}

func certificateRevokedAt(t *testing.T, db *store.DB, serial string) sql.NullTime {
	t.Helper()

	var revoked sql.NullTime
	query := db.Rebind("SELECT revoked_at FROM agent_certificate WHERE serial = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, serial).Scan(&revoked); err != nil {
		t.Fatalf("read the certificate revocation: %v", err)
	}
	return revoked
}
