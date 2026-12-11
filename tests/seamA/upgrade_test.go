package seama_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

const (
	upgradeTransitionsPath = "/api/v1/upgrade/transitions"
	upgradeCurrentPath     = "/api/v1/upgrade/transitions/current"
	upgradeAgentVersion    = "0.9.0"
	upgradeScopedUser      = "upgrade-operator@example"
)

func newUpgradeFixture(t *testing.T, db *store.DB) (*fixture, *compat.Service) {
	t.Helper()

	epoch := holdingEpoch{}
	service, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           epoch,
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: epoch, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	compatibility, err := compat.New(compat.Options{DB: db, Epoch: epoch, Attempts: attempts, Version: version.Current().Version})
	if err != nil {
		t.Fatalf("build the compatibility service: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: epoch, Attempts: attempts, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}

	registry := app.Registry(app.Dependencies{Store: db, Auth: service, Operation: operations, Compat: compatibility})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts}, compatibility
}

func TestTheUpgradeTransitionRouteOpensOneBoundedWindow(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, _ := newUpgradeFixture(t, db)
		bootstrapAdministrator(t, f)
		token := mintToken(t, f, managerUsername, managerPassword, "upgrade-operator")

		absent := f.do(t, newClient(t), http.MethodGet, upgradeCurrentPath, nil, bearer(token))
		requireRefusal(t, absent, http.StatusNotFound, api.CodeNotFound)
		if _, params := refusal(t, absent); params["reason"] != compat.ReasonTransitionAbsent {
			t.Fatalf("refusal params = %v, want reason %s", params, compat.ReasonTransitionAbsent)
		}

		opened := f.do(t, newClient(t), http.MethodPost, upgradeTransitionsPath, map[string]string{"agent_version": upgradeAgentVersion}, bearer(token))
		if opened.Status != http.StatusCreated {
			t.Fatalf("open status = %d (%s)", opened.Status, opened.Raw)
		}
		if field(t, opened, "state") != compat.StateOpen || field(t, opened, "agent_version") != upgradeAgentVersion {
			t.Fatalf("transition = %s", opened.Raw)
		}
		if field(t, opened, "manager_version") != version.Current().Version {
			t.Fatalf("manager version = %v, want %s", opened.Body["manager_version"], version.Current().Version)
		}
		startedAt, err := time.Parse(time.RFC3339Nano, field(t, opened, "started_at"))
		if err != nil {
			t.Fatalf("started_at is not a timestamp: %v", err)
		}
		expiresAt, err := time.Parse(time.RFC3339Nano, field(t, opened, "expires_at"))
		if err != nil {
			t.Fatalf("expires_at is not a timestamp: %v", err)
		}
		if window := expiresAt.Sub(startedAt); window != compat.Window {
			t.Fatalf("window = %v, want %v", window, compat.Window)
		}
		unresolved, ok := opened.Body["unresolved"].(map[string]any)
		if !ok || unresolved["intents"] != float64(0) || unresolved["attempts"] != float64(0) {
			t.Fatalf("unresolved = %v, want no outstanding work", opened.Body["unresolved"])
		}

		current := f.do(t, newClient(t), http.MethodGet, upgradeCurrentPath, nil, bearer(token))
		if current.Status != http.StatusOK {
			t.Fatalf("current status = %d (%s)", current.Status, current.Raw)
		}
		if field(t, current, "transition_id") != field(t, opened, "transition_id") {
			t.Fatalf("current transition = %s, want the opened one", current.Raw)
		}

		second := f.do(t, newClient(t), http.MethodPost, upgradeTransitionsPath, map[string]string{"agent_version": "0.8.0"}, bearer(token))
		requireRefusal(t, second, http.StatusConflict, api.CodeConflict)
		if _, params := refusal(t, second); params["reason"] != compat.ReasonTransitionOpen {
			t.Fatalf("second open = %v, want reason %s", params, compat.ReasonTransitionOpen)
		}

		supported := f.do(t, newClient(t), http.MethodPost, upgradeTransitionsPath, map[string]string{"agent_version": version.Current().Version}, bearer(token))
		requireRefusal(t, supported, http.StatusConflict, api.CodeConflict)
		if _, params := refusal(t, supported); params["reason"] != compat.ReasonPairSupported {
			t.Fatalf("same-version open = %v, want reason %s", params, compat.ReasonPairSupported)
		}

		empty := f.do(t, newClient(t), http.MethodPost, upgradeTransitionsPath, map[string]string{}, bearer(token))
		requireRefusal(t, empty, http.StatusBadRequest, api.CodeInvalidRequest)
		if _, params := refusal(t, empty); params["field"] != "agent_version" {
			t.Fatalf("empty agent version = %v, want the field", params)
		}

		scopedID := seedIdentity(t, db, upgradeScopedUser, readerPassword)
		seedGrant(t, db, scopedID, clusterA, "write", "upgrade")
		scoped := mintToken(t, f, upgradeScopedUser, readerPassword, "scoped-operator")
		refused := f.do(t, newClient(t), http.MethodPost, upgradeTransitionsPath, map[string]string{"agent_version": upgradeAgentVersion}, bearer(scoped))
		requireRefusal(t, refused, http.StatusForbidden, api.CodeForbidden)

		if n := count(t, db, "SELECT count(*) FROM upgrade_transition"); n != 1 {
			t.Fatalf("transitions = %d, want one", n)
		}
		started := lastUpgradeAudit(t, db, compat.ActionStart)
		if started.NewState != compat.StateOpen || started.ControllerEpoch != 1 {
			t.Fatalf("transition_start audit = %+v", started)
		}
		if started.Detail["agent_version"] != upgradeAgentVersion || started.Detail["window_seconds"] != float64(14400) {
			t.Fatalf("transition_start detail = %+v", started.Detail)
		}
	})
}

func TestTheUpgradeTransitionRouteReportsOutstandingWorkAtExpiry(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, compatibility := newUpgradeFixture(t, db)
		bootstrapAdministrator(t, f)
		token := mintToken(t, f, managerUsername, managerPassword, "upgrade-operator")

		opened := f.do(t, newClient(t), http.MethodPost, upgradeTransitionsPath, map[string]string{"agent_version": upgradeAgentVersion}, bearer(token))
		if opened.Status != http.StatusCreated {
			t.Fatalf("open status = %d (%s)", opened.Status, opened.Raw)
		}
		transitionID := field(t, opened, "transition_id")

		submitted := submit(t, f, token, managerOperationsPath, submitBody("upgrade-outstanding", singleOperationPlan()))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		claimed, err := f.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: "agent-old", Host: operationHostA})
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if !claimed.HasWork {
			t.Fatal("the claim received no work")
		}

		outstanding := f.do(t, newClient(t), http.MethodGet, upgradeCurrentPath, nil, bearer(token))
		if outstanding.Status != http.StatusOK {
			t.Fatalf("current status = %d (%s)", outstanding.Status, outstanding.Raw)
		}
		if counts, ok := outstanding.Body["unresolved"].(map[string]any); !ok || counts["intents"] != float64(1) || counts["attempts"] != float64(1) {
			t.Fatalf("unresolved = %v, want the issued attempt", outstanding.Body["unresolved"])
		}

		moveUpgradeIntoThePast(t, db, transitionID)
		expireLease(t, db)
		expiredBefore := f.do(t, newClient(t), http.MethodGet, upgradeCurrentPath, nil, bearer(token))
		if expiredBefore.Status != http.StatusOK {
			t.Fatalf("current status = %d (%s)", expiredBefore.Status, expiredBefore.Raw)
		}
		if field(t, expiredBefore, "state") != compat.StateExpired {
			t.Fatalf("state after the window = %v, want %s", expiredBefore.Body["state"], compat.StateExpired)
		}
		if counts, ok := expiredBefore.Body["unresolved"].(map[string]any); !ok || counts["intents"] != float64(1) || counts["attempts"] != float64(1) {
			t.Fatalf("unresolved before the reconciliation = %v, want the issued attempt", expiredBefore.Body["unresolved"])
		}

		verdict, err := compatibility.Evaluate(context.Background(), compat.Use{AgentVersion: upgradeAgentVersion})
		if err != nil {
			t.Fatalf("evaluate the expired pairing: %v", err)
		}
		if verdict.Kind != compat.KindRefused || verdict.Reason != compat.ReasonCompatibilityExpired {
			t.Fatalf("verdict = %+v, want %s", verdict, compat.ReasonCompatibilityExpired)
		}

		expired := f.do(t, newClient(t), http.MethodGet, upgradeCurrentPath, nil, bearer(token))
		if expired.Status != http.StatusOK {
			t.Fatalf("current status = %d (%s)", expired.Status, expired.Raw)
		}
		if field(t, expired, "state") != compat.StateExpired {
			t.Fatalf("state = %v, want %s", expired.Body["state"], compat.StateExpired)
		}
		if counts, ok := expired.Body["unresolved"].(map[string]any); !ok || counts["intents"] != float64(1) || counts["attempts"] != float64(0) {
			t.Fatalf("unresolved = %v, want the reconciled intent", expired.Body["unresolved"])
		}
		if n := count(t, db, "SELECT count(*) FROM upgrade_transition WHERE transition_id = ? AND state = 'expired'", transitionID); n != 1 {
			t.Fatalf("the transition is not recorded as expired")
		}
		if audit := lastUpgradeAudit(t, db, compat.ActionExpired); audit.NewState != compat.StateExpired || audit.ControllerEpoch != 1 {
			t.Fatalf("transition_expired audit = %+v", audit)
		}
	})
}

func expireLease(t *testing.T, db *store.DB) {
	t.Helper()

	query := "UPDATE target_intent SET lease_expires_at = CURRENT_TIMESTAMP(6) - INTERVAL '5 minutes'"
	if db.Engine() == store.EngineMySQL {
		query = "UPDATE target_intent SET lease_expires_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 5 MINUTE)"
	}
	if _, err := db.SQL().ExecContext(context.Background(), db.Rebind(query)); err != nil {
		t.Fatalf("expire the outstanding lease: %v", err)
	}
}

func moveUpgradeIntoThePast(t *testing.T, db *store.DB, transitionID string) {
	t.Helper()

	query := "UPDATE upgrade_transition SET started_at = CURRENT_TIMESTAMP(6) - INTERVAL '5 hours' WHERE transition_id = ?"
	if db.Engine() == store.EngineMySQL {
		query = "UPDATE upgrade_transition SET started_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 5 HOUR) WHERE transition_id = ?"
	}
	if _, err := db.SQL().ExecContext(context.Background(), db.Rebind(query), transitionID); err != nil {
		t.Fatalf("move the upgrade window into the past: %v", err)
	}
}

type upgradeAudit struct {
	NewState        string
	ControllerEpoch int64
	Detail          map[string]any
}

func lastUpgradeAudit(t *testing.T, db *store.DB, action string) upgradeAudit {
	t.Helper()

	var row upgradeAudit
	var newState, detail sql.NullString
	query := db.Rebind("SELECT new_state, controller_epoch, detail FROM management_audit WHERE action = ? ORDER BY audit_id DESC LIMIT 1")
	if err := db.SQL().QueryRowContext(context.Background(), query, action).Scan(&newState, &row.ControllerEpoch, &detail); err != nil {
		t.Fatalf("read the %s audit row: %v", action, err)
	}
	row.NewState = newState.String
	row.Detail = map[string]any{}
	if detail.Valid {
		if err := json.Unmarshal([]byte(detail.String), &row.Detail); err != nil {
			t.Fatalf("decode the %s audit detail: %v", action, err)
		}
	}
	return row
}
