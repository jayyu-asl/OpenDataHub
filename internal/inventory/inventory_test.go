package inventory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type holdingEpoch struct{}

func (holdingEpoch) Holds() bool { return true }

func (holdingEpoch) Value() int64 { return 1 }

func newService(t *testing.T, db *store.DB) *inventory.Service {
	t.Helper()

	service, err := inventory.New(inventory.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	return service
}

func administrator() api.Principal {
	return api.Principal{
		Identity:  "administrator@example",
		Effective: "administrator@example",
		Method:    "bearer",
		Grants:    []api.Grant{{Scope: "*", Verb: "*", Object: "*"}},
	}
}

func TestInventoryCreatesClustersHostsAndTokens(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		ctx := context.Background()

		cluster, err := service.CreateCluster(ctx, administrator(), "cluster-a")
		if err != nil {
			t.Fatalf("create the cluster: %v", err)
		}
		if cluster.Name != "cluster-a" || cluster.CreatedAt.IsZero() {
			t.Fatalf("cluster = %+v", cluster)
		}
		if _, err := service.CreateCluster(ctx, administrator(), "cluster-a"); !isDenial(err, api.CodeConflict) {
			t.Fatalf("duplicate cluster = %v, want conflict", err)
		}

		host, err := service.CreateHost(ctx, administrator(), "cluster-a", "node-a.example.test", "SHA256:abc", nil)
		if err != nil {
			t.Fatalf("create the host: %v", err)
		}
		if host.State != inventory.StateInventory || host.Cluster != "cluster-a" || host.HostID == "" {
			t.Fatalf("host = %+v", host)
		}
		if host.AgentID != nil || host.EnrolledAt != nil || host.LastSeenAt != nil {
			t.Fatalf("a fresh host carries agent facts: %+v", host)
		}
		if _, err := service.CreateHost(ctx, administrator(), "cluster-a", "node-a.example.test", "SHA256:abc", nil); !isDenial(err, api.CodeConflict) {
			t.Fatalf("duplicate host = %v, want conflict", err)
		}
		if _, err := service.CreateHost(ctx, administrator(), "absent", "node-b.example.test", "SHA256:def", nil); !isDenial(err, api.CodeNotFound) {
			t.Fatalf("host in an absent cluster = %v, want not found", err)
		}

		issued, err := service.IssueEnrollmentToken(ctx, administrator(), "cluster-a", host.HostID)
		if err != nil {
			t.Fatalf("issue the token: %v", err)
		}
		if issued.Token == "" || issued.TokenID == "" || issued.HostID != host.HostID {
			t.Fatalf("token = %+v", issued)
		}
		lifetime := issued.ExpiresAt.Sub(issuedTime(t, db, issued.TokenID))
		if lifetime != inventory.TokenLifetime {
			t.Fatalf("token lifetime = %v, want %v", lifetime, inventory.TokenLifetime)
		}

		reissued, err := service.IssueEnrollmentToken(ctx, administrator(), "cluster-a", host.HostID)
		if err != nil {
			t.Fatalf("reissue the token: %v", err)
		}
		if reissued.Token == issued.Token || reissued.TokenID == issued.TokenID {
			t.Fatal("reissue returned the same token")
		}
		originalExpiry := issuedExpiry(t, db, issued.TokenID)
		if !originalExpiry.Equal(issued.ExpiresAt) {
			t.Fatalf("the original expiry moved to %v, want %v", originalExpiry, issued.ExpiresAt)
		}
	})
}

func TestListClustersFollowsTheGrants(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		service := newService(t, db)
		ctx := context.Background()
		for _, name := range []string{"cluster-a", "cluster-b"} {
			if _, err := service.CreateCluster(ctx, administrator(), name); err != nil {
				t.Fatalf("create %s: %v", name, err)
			}
		}

		wide, err := service.ListClusters(ctx, administrator())
		if err != nil {
			t.Fatalf("list as the administrator: %v", err)
		}
		if len(wide) != 2 {
			t.Fatalf("administrator clusters = %+v, want both", wide)
		}

		scoped := api.Principal{Identity: "reader@example", Effective: "reader@example", Grants: []api.Grant{{Scope: "cluster-b", Verb: "read", Object: "host"}}}
		visible, err := service.ListClusters(ctx, scoped)
		if err != nil {
			t.Fatalf("list as the reader: %v", err)
		}
		if len(visible) != 1 || visible[0].Name != "cluster-b" {
			t.Fatalf("reader clusters = %+v, want cluster-b", visible)
		}
	})
}

func isDenial(err error, code string) bool {
	var denial *api.Denial
	return errors.As(err, &denial) && denial.Code == code
}

func issuedTime(t *testing.T, db *store.DB, tokenID string) time.Time {
	t.Helper()

	var created time.Time
	query := db.Rebind("SELECT created_at FROM enrollment_token WHERE token_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, tokenID).Scan(&created); err != nil {
		t.Fatalf("read the token creation: %v", err)
	}
	return created.UTC()
}

func issuedExpiry(t *testing.T, db *store.DB, tokenID string) time.Time {
	t.Helper()

	var expires time.Time
	query := db.Rebind("SELECT expires_at FROM enrollment_token WHERE token_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, tokenID).Scan(&expires); err != nil {
		t.Fatalf("read the token expiry: %v", err)
	}
	return expires.UTC()
}
