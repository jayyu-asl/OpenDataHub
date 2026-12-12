package seama_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/epoch"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const epochPath = "/api/v1/epoch"

func newAuthority(t *testing.T, db *store.DB, lease time.Duration, heartbeat time.Duration) *epoch.Service {
	t.Helper()

	authority, err := epoch.New(epoch.Options{DB: db, Lease: lease, Heartbeat: heartbeat})
	if err != nil {
		t.Fatalf("build the epoch service: %v", err)
	}
	return authority
}

func takeEpoch(t *testing.T, authority *epoch.Service) epoch.Status {
	t.Helper()

	status, err := authority.Take(context.Background())
	if err != nil {
		t.Fatalf("take the controller epoch: %v", err)
	}
	return status
}

func newEpochFixture(t *testing.T, db *store.DB, authority *epoch.Service) *fixture {
	t.Helper()

	service, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           authority,
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}

	registry := app.Registry(app.Dependencies{Store: db, Auth: service, Epoch: authority})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)
	return &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t)}
}

func expireEpochRow(t *testing.T, db *store.DB) {
	t.Helper()

	moved := "UPDATE controller_epoch SET expires_at = CURRENT_TIMESTAMP(6) - INTERVAL '1 second' WHERE epoch_id = 1"
	if db.Engine() == store.EngineMySQL {
		moved = "UPDATE controller_epoch SET expires_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 1 SECOND) WHERE epoch_id = 1"
	}
	execute(t, db, moved)
}

func extendEpochRow(t *testing.T, db *store.DB) {
	t.Helper()

	moved := "UPDATE controller_epoch SET expires_at = CURRENT_TIMESTAMP(6) + INTERVAL '5 minutes' WHERE epoch_id = 1"
	if db.Engine() == store.EngineMySQL {
		moved = "UPDATE controller_epoch SET expires_at = DATE_ADD(CURRENT_TIMESTAMP(6), INTERVAL 5 MINUTE) WHERE epoch_id = 1"
	}
	execute(t, db, moved)
}

type epochAudit struct {
	Identifier      int64
	Actor           string
	Action          string
	ObjectType      string
	ObjectID        string
	PrevState       string
	NewState        string
	ControllerEpoch int64
	Detail          map[string]any
}

func epochAudits(t *testing.T, db *store.DB) []epochAudit {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(),
		"SELECT audit_id, actor, action, object_type, object_id, prev_state, new_state, controller_epoch, detail FROM management_audit ORDER BY audit_id")
	if err != nil {
		t.Fatalf("read the audit chain: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var found []epochAudit
	for rows.Next() {
		var row epochAudit
		var prevState, newState, detail sql.NullString
		if err := rows.Scan(&row.Identifier, &row.Actor, &row.Action, &row.ObjectType, &row.ObjectID,
			&prevState, &newState, &row.ControllerEpoch, &detail); err != nil {
			t.Fatalf("read an audit row: %v", err)
		}
		row.PrevState = prevState.String
		row.NewState = newState.String
		row.Detail = map[string]any{}
		if detail.Valid {
			if err := json.Unmarshal([]byte(detail.String), &row.Detail); err != nil {
				t.Fatalf("decode the audit detail: %v", err)
			}
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the audit chain: %v", err)
	}
	return found
}

func lastEpochAudit(t *testing.T, rows []epochAudit, action string) epochAudit {
	t.Helper()

	var found *epochAudit
	for index := range rows {
		if rows[index].Action == action {
			found = &rows[index]
		}
	}
	if found == nil {
		t.Fatalf("the chain carries no %s row: %+v", action, rows)
	}
	return *found
}

func requireEpochRefusal(t *testing.T, response apiResponse) {
	t.Helper()

	requireRefusal(t, response, http.StatusForbidden, api.CodeForbidden)
	_, params := refusal(t, response)
	if params["reason"] != "epoch_not_held" {
		t.Fatalf("refusal params = %v, want reason epoch_not_held", params)
	}
}

func TestTwoManagersElectOneWriter(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		writer := newAuthority(t, db, 30*time.Second, 10*time.Second)
		taken := takeEpoch(t, writer)
		if taken.Role != epoch.RoleActive || taken.Epoch != 1 {
			t.Fatalf("first take = %+v, want the active role at epoch 1", taken)
		}

		reader := newAuthority(t, db, 30*time.Second, 10*time.Second)
		standby := takeEpoch(t, reader)
		if standby.Role != epoch.RoleStandby {
			t.Fatalf("second take = %+v, want the standby role", standby)
		}
		if standby.Epoch != taken.Epoch || standby.Holder != taken.Holder {
			t.Fatalf("second take = %+v, want the live holder %+v", standby, taken)
		}
		if !writer.Holds() || reader.Holds() {
			t.Fatalf("roles = %q/%q, want exactly one writer", writer.Role(), reader.Role())
		}

		writerFixture := newEpochFixture(t, db, writer)
		readerFixture := newEpochFixture(t, db, reader)

		issued, err := auth.IssueBootstrapToken(context.Background(), db, time.Minute)
		if err != nil {
			t.Fatalf("issue the bootstrap token: %v", err)
		}
		refusedBootstrap := readerFixture.do(t, readerFixture.guest, http.MethodPost, bootstrapPath, map[string]string{
			"token":    issued.Token,
			"username": managerUsername,
			"password": managerPassword,
		}, nil)
		requireEpochRefusal(t, refusedBootstrap)
		if denial := lastEpochAudit(t, epochAudits(t, db), "deny"); denial.Detail["reason"] != "epoch_not_held" ||
			denial.ObjectID != "bootstrapAdministrator" {
			t.Fatalf("denial = %+v, want the audited bootstrap refusal", denial)
		}
		if count(t, db, "SELECT count(*) FROM identity") != 0 {
			t.Fatal("the standby created an identity")
		}

		bootstrapAdministrator(t, writerFixture)
		csrfToken := field(t, signIn(t, writerFixture, managerUsername, managerPassword), "csrf_token")
		created := writerFixture.call(t, http.MethodPost, tokensPath, map[string]string{"name": "automation"}, csrf(csrfToken))
		if created.Status != http.StatusCreated {
			t.Fatalf("create status = %d (%s)", created.Status, created.Raw)
		}
		raw := field(t, created, "token")

		refusedWrite := readerFixture.do(t, newClient(t), http.MethodPost, tokensPath, map[string]string{"name": "second"}, bearer(raw))
		requireEpochRefusal(t, refusedWrite)
		denial := lastEpochAudit(t, epochAudits(t, db), "deny")
		if denial.ObjectID != "createToken" || denial.Detail["code"] != api.CodeForbidden || denial.Detail["reason"] != "epoch_not_held" {
			t.Fatalf("denial = %+v, want the audited epoch refusal", denial)
		}
		if denial.Actor != managerUsername {
			t.Fatalf("denial actor = %q, want the attempted identity", denial.Actor)
		}
		if count(t, db, "SELECT count(*) FROM bearer_token") != 1 {
			t.Fatal("the standby issued a bearer token")
		}

		standbyView := readerFixture.do(t, newClient(t), http.MethodGet, epochPath, nil, bearer(raw))
		if standbyView.Status != http.StatusOK {
			t.Fatalf("standby epoch status = %d (%s)", standbyView.Status, standbyView.Raw)
		}
		if field(t, standbyView, "role") != epoch.RoleStandby || field(t, standbyView, "holder") != taken.Holder {
			t.Fatalf("standby epoch view = %s", standbyView.Raw)
		}

		signIn(t, readerFixture, managerUsername, managerPassword)
		if view := readerFixture.call(t, http.MethodGet, sessionPath, nil, nil); view.Status != http.StatusOK {
			t.Fatalf("standby session view = %d (%s)", view.Status, view.Raw)
		}

		writerView := writerFixture.do(t, newClient(t), http.MethodGet, epochPath, nil, bearer(raw))
		if field(t, writerView, "role") != epoch.RoleActive {
			t.Fatalf("writer epoch view = %s", writerView.Raw)
		}
		second := writerFixture.call(t, http.MethodPost, tokensPath, map[string]string{"name": "automation-2"}, csrf(csrfToken))
		if second.Status != http.StatusCreated {
			t.Fatalf("the writer was refused: %d (%s)", second.Status, second.Raw)
		}
	})
}

func TestConcurrentFirstTakeElectsExactlyOneWriter(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		candidates := []*epoch.Service{
			newAuthority(t, db, 30*time.Second, 10*time.Second),
			newAuthority(t, db, 30*time.Second, 10*time.Second),
			newAuthority(t, db, 30*time.Second, 10*time.Second),
		}
		statuses := make([]epoch.Status, len(candidates))
		failures := make([]error, len(candidates))
		var running sync.WaitGroup
		for index := range candidates {
			running.Add(1)
			go func(index int) {
				defer running.Done()
				statuses[index], failures[index] = candidates[index].Take(context.Background())
			}(index)
		}
		running.Wait()

		active := 0
		for index := range statuses {
			if failures[index] != nil {
				t.Fatalf("candidate %d: %v", index, failures[index])
			}
			if statuses[index].Role == epoch.RoleActive {
				active++
				if statuses[index].Epoch != 1 {
					t.Fatalf("the first epoch = %d, want 1", statuses[index].Epoch)
				}
			}
		}
		if active != 1 {
			t.Fatalf("active candidates = %d, want exactly one (%+v)", active, statuses)
		}
		if count(t, db, "SELECT count(*) FROM controller_epoch") != 1 {
			t.Fatal("the concurrent first take seeded more than one row")
		}
	})
}

func TestExpiredLeaseElectsExactlyOneNewHolder(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		killed := newAuthority(t, db, 30*time.Second, 10*time.Second)
		taken := takeEpoch(t, killed)
		expireEpochRow(t, db)

		candidates := []*epoch.Service{
			newAuthority(t, db, 30*time.Second, 10*time.Second),
			newAuthority(t, db, 30*time.Second, 10*time.Second),
		}
		statuses := make([]epoch.Status, len(candidates))
		failures := make([]error, len(candidates))
		var running sync.WaitGroup
		for index := range candidates {
			running.Add(1)
			go func(index int) {
				defer running.Done()
				statuses[index], failures[index] = candidates[index].Take(context.Background())
			}(index)
		}
		running.Wait()

		active := 0
		var winner epoch.Status
		for index := range statuses {
			if failures[index] != nil {
				t.Fatalf("candidate %d: %v", index, failures[index])
			}
			if statuses[index].Epoch <= taken.Epoch {
				t.Fatalf("candidate %d holds epoch %d, want it above the expired %d", index, statuses[index].Epoch, taken.Epoch)
			}
			if statuses[index].Role == epoch.RoleActive {
				active++
				winner = statuses[index]
			}
		}
		if active != 1 {
			t.Fatalf("active candidates = %d, want exactly one (%+v)", active, statuses)
		}
		if count(t, db, "SELECT count(*) FROM controller_epoch") != 1 {
			t.Fatal("the epoch table carries more than one row")
		}
		if count(t, db, "SELECT count(*) FROM controller_epoch WHERE holder = ?", winner.Holder) != 1 {
			t.Fatalf("the winner %s does not hold the single epoch row", winner.Holder)
		}

		restarted := newAuthority(t, db, 30*time.Second, 10*time.Second)
		if status := takeEpoch(t, restarted); status.Role != epoch.RoleStandby || status.Epoch != winner.Epoch {
			t.Fatalf("restart = %+v, want the standby role on epoch %d", status, winner.Epoch)
		}
	})
}

func TestOwnershipFollowsTheDatabaseClock(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		lease := 50 * time.Millisecond
		holder := newAuthority(t, db, lease, 25*time.Millisecond)
		takeEpoch(t, holder)
		extendEpochRow(t, db)

		time.Sleep(200 * time.Millisecond)
		if err := holder.Renew(context.Background()); err != nil {
			t.Fatalf("the holder lost a lease the database still considers live: %v", err)
		}
		extendEpochRow(t, db)

		rival := newAuthority(t, db, lease, 25*time.Millisecond)
		if status := takeEpoch(t, rival); status.Role != epoch.RoleStandby {
			t.Fatalf("rival = %+v, want the standby role while the database lease is live", status)
		}

		expireEpochRow(t, db)
		if err := holder.Renew(context.Background()); !errors.Is(err, epoch.ErrLost) {
			t.Fatalf("renew after the database lease expired = %v, want a lost epoch", err)
		}
		if holder.Holds() {
			t.Fatal("the holder still claims write authority after the lease expired")
		}
		status := takeEpoch(t, rival)
		if status.Role != epoch.RoleActive || status.Epoch != 2 {
			t.Fatalf("takeover = %+v, want the active role at epoch 2", status)
		}
	})
}

func TestGracefulReleaseAdmitsExactlyOneWriter(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		first := newAuthority(t, db, 30*time.Second, 10*time.Second)
		taken := takeEpoch(t, first)
		if err := first.Release(context.Background()); err != nil {
			t.Fatalf("release: %v", err)
		}
		if first.Holds() {
			t.Fatal("the released manager still claims write authority")
		}
		if count(t, db, "SELECT count(*) FROM controller_epoch WHERE epoch_id = 1 AND expires_at <= CURRENT_TIMESTAMP(6)") != 1 {
			t.Fatal("the release did not expire the epoch immediately")
		}
		released := lastEpochAudit(t, epochAudits(t, db), "epoch_release")
		if released.Actor != taken.Holder || released.NewState != "released" || released.ControllerEpoch != taken.Epoch {
			t.Fatalf("release audit = %+v, want the released holder", released)
		}

		candidates := []*epoch.Service{
			newAuthority(t, db, 30*time.Second, 10*time.Second),
			newAuthority(t, db, 30*time.Second, 10*time.Second),
		}
		statuses := make([]epoch.Status, len(candidates))
		var running sync.WaitGroup
		for index := range candidates {
			running.Add(1)
			go func(index int) {
				defer running.Done()
				statuses[index], _ = candidates[index].Take(context.Background())
			}(index)
		}
		running.Wait()

		active := 0
		for index := range statuses {
			if statuses[index].Role == epoch.RoleActive {
				active++
				if statuses[index].Epoch != taken.Epoch+1 {
					t.Fatalf("new epoch = %d, want %d", statuses[index].Epoch, taken.Epoch+1)
				}
			}
		}
		if active != 1 {
			t.Fatalf("active candidates = %d, want exactly one (%+v)", active, statuses)
		}

		restarted := newAuthority(t, db, 30*time.Second, 10*time.Second)
		if status := takeEpoch(t, restarted); status.Role != epoch.RoleStandby {
			t.Fatalf("restart = %+v, want the standby role", status)
		}
	})
}

func TestManagementWritesRecordTheCurrentEpoch(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		authority := newAuthority(t, db, 30*time.Second, 10*time.Second)
		taken := takeEpoch(t, authority)
		f := newEpochFixture(t, db, authority)
		bootstrapAdministrator(t, f)
		csrfToken := field(t, signIn(t, f, managerUsername, managerPassword), "csrf_token")
		created := f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "automation"}, csrf(csrfToken))
		if created.Status != http.StatusCreated {
			t.Fatalf("create status = %d (%s)", created.Status, created.Raw)
		}
		tokenID := field(t, created, "token_id")
		if revoked := f.call(t, http.MethodDelete, tokensPath+"/"+tokenID, nil, csrf(csrfToken)); revoked.Status != http.StatusOK {
			t.Fatalf("revoke status = %d (%s)", revoked.Status, revoked.Raw)
		}

		verification := f.call(t, http.MethodGet, auditPath, nil, nil)
		if verification.Status != http.StatusOK {
			t.Fatalf("audit verification status = %d (%s)", verification.Status, verification.Raw)
		}

		rows := epochAudits(t, db)
		for _, action := range []string{"bootstrap", "token_create", "token_revoke", "authorize"} {
			row := lastEpochAudit(t, rows, action)
			if row.ControllerEpoch != taken.Epoch {
				t.Fatalf("%s records epoch %d, want %d", action, row.ControllerEpoch, taken.Epoch)
			}
		}

		takeover := lastEpochAudit(t, rows, "epoch_takeover")
		if takeover.Actor != taken.Holder || takeover.ObjectType != "controller_epoch" || takeover.ObjectID != "1" {
			t.Fatalf("takeover = %+v, want an attributable authority change", takeover)
		}
		if takeover.ControllerEpoch != taken.Epoch || takeover.NewState != "1" {
			t.Fatalf("takeover = %+v, want epoch %d", takeover, taken.Epoch)
		}

		if err := authority.Release(context.Background()); err != nil {
			t.Fatalf("release: %v", err)
		}
		released := lastEpochAudit(t, epochAudits(t, db), "epoch_release")
		if released.Actor != taken.Holder || released.PrevState != "1" {
			t.Fatalf("release = %+v, want the released holder", released)
		}

		successor := newAuthority(t, db, 30*time.Second, 10*time.Second)
		if status := takeEpoch(t, successor); status.Role != epoch.RoleActive || status.Epoch != taken.Epoch+1 {
			t.Fatalf("successor = %+v, want the active role", status)
		}
		expireEpochRow(t, db)
		if err := successor.Renew(context.Background()); !errors.Is(err, epoch.ErrLost) {
			t.Fatalf("renew after expiry = %v, want a lost epoch", err)
		}
		lost := lastEpochAudit(t, epochAudits(t, db), "epoch_lost")
		if lost.Actor != successor.Holder() || lost.NewState != "lost" {
			t.Fatalf("loss = %+v, want the successor holder", lost)
		}
		if lost.PrevState != "2" || lost.Detail["reason"] == nil {
			t.Fatalf("loss = %+v, want the lost epoch and its reason", lost)
		}
	})
}

func TestEpochRouteReportsTheAuthorityAndRefusesAnonymousReads(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		authority := newAuthority(t, db, 30*time.Second, 10*time.Second)
		taken := takeEpoch(t, authority)
		f := newEpochFixture(t, db, authority)

		uninitialized := f.do(t, newClient(t), http.MethodGet, epochPath, nil, nil)
		requireRefusal(t, uninitialized, http.StatusConflict, api.CodeBootstrapRequired)

		bootstrapAdministrator(t, f)
		anonymous := f.do(t, newClient(t), http.MethodGet, epochPath, nil, nil)
		requireRefusal(t, anonymous, http.StatusUnauthorized, api.CodeUnauthorized)
		if chain := epochAudits(t, db); lastEpochAudit(t, chain, "deny").ObjectID != "getEpoch" {
			t.Fatalf("the anonymous read was not audited as a denial: %+v", chain)
		}

		csrfToken := field(t, signIn(t, f, managerUsername, managerPassword), "csrf_token")
		created := f.call(t, http.MethodPost, tokensPath, map[string]string{"name": "automation"}, csrf(csrfToken))
		raw := field(t, created, "token")

		view := f.do(t, newClient(t), http.MethodGet, epochPath, nil, bearer(raw))
		if view.Status != http.StatusOK {
			t.Fatalf("epoch status = %d (%s)", view.Status, view.Raw)
		}
		if field(t, view, "role") != epoch.RoleActive {
			t.Fatalf("role = %v", view.Body["role"])
		}
		if field(t, view, "holder") != taken.Holder {
			t.Fatalf("holder = %v, want %s", view.Body["holder"], taken.Holder)
		}
		if epochValue, _ := view.Body["epoch"].(float64); int64(epochValue) != taken.Epoch {
			t.Fatalf("epoch = %v, want %d", view.Body["epoch"], taken.Epoch)
		}
		if _, err := time.Parse(time.RFC3339Nano, field(t, view, "expires_at")); err != nil {
			t.Fatalf("expires_at is not a timestamp: %v", err)
		}
		for key := range view.Body {
			if key != "role" && key != "epoch" && key != "holder" && key != "expires_at" {
				t.Fatalf("the epoch view carries the extra key %q", key)
			}
		}
	})
}
