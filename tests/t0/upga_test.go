package t0_test

import (
	"context"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func runUPGA(t *testing.T) {
	clearRecord(t, t0CaseUPGA)

	observed := make([]string, 0, 12)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		f := newFixture(t, db, "")
		held := f.take(t)
		f.startChannel(t, f.identity)
		agent := f.enrol(t)

		issued := f.seedWork(t, agent.agentID, t0HostName, "upg-issued")
		outstanding := f.seedWork(t, agent.agentID, t0HostName+"-b", "upg-outstanding")
		expireThroughTheDatabaseClock(t, db, outstanding.IntentID)

		transition, err := f.compat.Start(ctx, t0Actor, t0OldAgent)
		if err != nil {
			t.Fatalf("start the upgrade transition: %v", err)
		}
		if transition.State != compat.StateOpen || transition.ExpiresAt.Sub(transition.StartedAt) != compat.Window {
			t.Fatalf("transition = %+v, want an open four hour window", transition)
		}

		hello, err := agent.client.Hello(ctx, &agentv1.HelloRequest{AgentId: agent.agentID, AgentVersion: t0OldAgent, EpochSeen: held.Epoch})
		if err != nil {
			t.Fatalf("Hello inside the window: %v", err)
		}
		if !hello.GetAccepted() || !hello.GetCompatibility() {
			t.Fatalf("Hello inside the window = %+v, want an admitted compatibility use", hello)
		}
		beat, err := agent.client.Heartbeat(ctx, &agentv1.HeartbeatRequest{AgentId: agent.agentID, AgentVersion: t0OldAgent, EpochSeen: held.Epoch})
		if err != nil {
			t.Fatalf("heartbeat inside the window: %v", err)
		}
		if !beat.GetAccepted() || !beat.GetCompatibility() {
			t.Fatalf("heartbeat inside the window = %+v, want an admitted compatibility use", beat)
		}
		claim, err := agent.client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agent.agentID, AgentVersion: t0OldAgent, EpochSeen: held.Epoch})
		if err != nil {
			t.Fatalf("claim inside the window: %v", err)
		}
		if claim.GetHasWork() || claim.GetReason() != compat.ReasonWindowRefused {
			t.Fatalf("claim inside the window = %+v, want no work and %s", claim, compat.ReasonWindowRefused)
		}
		result, err := agent.client.Result(ctx, &agentv1.ResultRequest{
			AgentId:       agent.agentID,
			AttemptId:     issued.AttemptID,
			Fence:         issued.Fence,
			Outcome:       effect.OutcomeObserved,
			Probe:         "unit_active",
			ObservedState: effect.StateActive,
		})
		if err != nil {
			t.Fatalf("result inside the window: %v", err)
		}
		if !result.GetAccepted() {
			t.Fatalf("result for already issued work = %+v, want accepted", result)
		}
		if state, _, _ := intentRecord(t, db, issued.IntentID); state != attempt.IntentCompleted {
			t.Fatalf("the already issued work = %s, want completed by the old agent", state)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 2 {
			t.Fatalf("attempts = %d, want the two issued before the window and none from it", n)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", compat.ActionAccepted); n != 2 {
			t.Fatalf("compatibility_accepted audits = %d, want the hello and the result", n)
		}

		f.clock.Advance(compat.Window + time.Minute)
		expired, err := agent.client.Hello(ctx, &agentv1.HelloRequest{AgentId: agent.agentID, AgentVersion: t0OldAgent, EpochSeen: held.Epoch})
		if err != nil {
			t.Fatalf("Hello after the controlled clock left the window: %v", err)
		}
		if expired.GetAccepted() || expired.GetReason() != compat.ReasonCompatibilityExpired {
			t.Fatalf("Hello after the window = %+v, want %s", expired, compat.ReasonCompatibilityExpired)
		}
		expiredBeat, err := agent.client.Heartbeat(ctx, &agentv1.HeartbeatRequest{AgentId: agent.agentID, AgentVersion: t0OldAgent, EpochSeen: held.Epoch})
		if err != nil {
			t.Fatalf("heartbeat after the window: %v", err)
		}
		if expiredBeat.GetAccepted() || expiredBeat.GetReason() != compat.ReasonCompatibilityExpired {
			t.Fatalf("heartbeat after the window = %+v, want %s", expiredBeat, compat.ReasonCompatibilityExpired)
		}
		expiredClaim, err := agent.client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agent.agentID, AgentVersion: t0OldAgent, EpochSeen: held.Epoch})
		if err != nil {
			t.Fatalf("claim after the window: %v", err)
		}
		if expiredClaim.GetHasWork() {
			t.Fatalf("claim after the window = %+v, want no work", expiredClaim)
		}
		status, err := f.compat.Status(ctx)
		if err != nil {
			t.Fatalf("read the transition status: %v", err)
		}
		if status.State != compat.StateExpired || status.Unresolved.Intents != 1 || status.Unresolved.Attempts != 0 {
			t.Fatalf("status = %+v, want the expired window with one reconciled intent", status)
		}
		if state, _, _ := intentRecord(t, db, outstanding.IntentID); state != attempt.IntentUnresolved {
			t.Fatalf("the outstanding work = %s, want it reconciled as unresolved", state)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt WHERE intent_id = ? AND state = ?", outstanding.IntentID, attempt.AttemptAbandoned); n != 1 {
			t.Fatalf("the reconciled attempt of %s is not abandoned", outstanding.IntentID)
		}

		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", compat.ActionExpired); n != 1 {
			t.Fatalf("transition_expired audits = %d, want the controlled expiry", n)
		}
		onTheDatabaseClock, err := compat.New(compat.Options{DB: db, Epoch: f.epoch, Attempts: f.attempts, Version: t0Version})
		if err != nil {
			t.Fatalf("build the compatibility service on the database clock: %v", err)
		}
		persistedNow, err := db.Now(ctx)
		if err != nil {
			t.Fatalf("read the database clock: %v", err)
		}
		if !persistedNow.Before(transition.ExpiresAt) {
			t.Fatalf("the database clock %s already passed the controlled window end %s", persistedNow, transition.ExpiresAt)
		}
		recordedExpiry, err := onTheDatabaseClock.Evaluate(ctx, compat.Use{AgentVersion: t0OldAgent})
		if err != nil {
			t.Fatalf("evaluate the recorded expiry on the database clock: %v", err)
		}
		if recordedExpiry.Admitted() || recordedExpiry.Reason != compat.ReasonCompatibilityExpired {
			t.Fatalf("a recorded expiry inside the clock window = %+v, want %s", recordedExpiry, compat.ReasonCompatibilityExpired)
		}

		unpaired, err := agent.client.Hello(ctx, &agentv1.HelloRequest{AgentId: agent.agentID, AgentVersion: t0Unknown, EpochSeen: held.Epoch})
		if err != nil {
			t.Fatalf("Hello for an undeclared version: %v", err)
		}
		if unpaired.GetAccepted() || unpaired.GetReason() != compat.ReasonPairUnsupported {
			t.Fatalf("Hello for an undeclared version = %+v, want %s", unpaired, compat.ReasonPairUnsupported)
		}

		persistedDatabase := storetest.Create(t, db.Engine())
		persistedDB := openMigrated(t, persistedDatabase)
		pf := newFixture(t, persistedDB, persistedDatabase.DSN)
		pf.take(t)

		instance, err := compat.New(compat.Options{DB: persistedDB, Epoch: pf.epoch, Attempts: pf.attempts, Version: t0Version})
		if err != nil {
			t.Fatalf("build the persisted clock compatibility service: %v", err)
		}
		restarted, err := compat.New(compat.Options{DB: persistedDB, Epoch: pf.epoch, Attempts: pf.attempts, Version: t0Version})
		if err != nil {
			t.Fatalf("build the restarted compatibility service: %v", err)
		}
		second, err := instance.Start(ctx, t0Actor, t0OldAgent)
		if err != nil {
			t.Fatalf("start the persisted transition: %v", err)
		}
		if second.ExpiresAt.Sub(second.StartedAt) != compat.Window {
			t.Fatalf("the persisted window = %s, want %s", second.ExpiresAt.Sub(second.StartedAt), compat.Window)
		}
		admitted, err := restarted.Evaluate(ctx, compat.Use{AgentVersion: t0OldAgent})
		if err != nil {
			t.Fatalf("evaluate the persisted window: %v", err)
		}
		if !admitted.Admitted() {
			t.Fatalf("the restarted manager inside the persisted window = %+v, want admitted", admitted)
		}
		reopened, err := restarted.Status(ctx)
		if err != nil {
			t.Fatalf("read the persisted transition: %v", err)
		}
		if !reopened.StartedAt.Equal(second.StartedAt) {
			t.Fatalf("the persisted transition start moved from %s to %s across the restart", second.StartedAt, reopened.StartedAt)
		}
		persistedExpiry, err := persistedDB.Now(ctx)
		if err != nil {
			t.Fatalf("read the database clock: %v", err)
		}
		execute(t, persistedDB, "UPDATE upgrade_transition SET started_at = ? WHERE transition_id = ?", persistedExpiry.Add(-5*time.Hour), second.TransitionID)
		afterExpiry, err := restarted.Evaluate(ctx, compat.Use{AgentVersion: t0OldAgent})
		if err != nil {
			t.Fatalf("evaluate the expired persisted window: %v", err)
		}
		if afterExpiry.Admitted() || afterExpiry.Reason != compat.ReasonCompatibilityExpired {
			t.Fatalf("the persisted window past four hours = %+v, want %s", afterExpiry, compat.ReasonCompatibilityExpired)
		}
		persistedStatus, err := restarted.Status(ctx)
		if err != nil {
			t.Fatalf("read the expired persisted transition: %v", err)
		}
		if persistedStatus.State != compat.StateExpired {
			t.Fatalf("the persisted transition = %s, want expired", persistedStatus.State)
		}
		if n := count(t, persistedDB, "SELECT count(*) FROM management_audit WHERE action = ?", compat.ActionExpired); n != 1 {
			t.Fatalf("transition_expired audits on the persisted clock = %d, want 1", n)
		}
		if _, err := restarted.Start(ctx, t0Actor, t0Unknown); err != nil {
			t.Fatalf("start the transition for the undeclared pair: %v", err)
		}
		mismatched, err := restarted.Evaluate(ctx, compat.Use{AgentVersion: t0OldAgent})
		if err != nil {
			t.Fatalf("evaluate the undeclared pair: %v", err)
		}
		if mismatched.Admitted() || mismatched.Reason != compat.ReasonPairUnsupported {
			t.Fatalf("the undeclared pair = %+v, want %s", mismatched, compat.ReasonPairUnsupported)
		}

		observed = append(observed,
			string(db.Engine())+": inside the controlled four hour window the old agent was admitted for a heartbeat and for the result of already issued work, and its claim for new work was refused with "+compat.ReasonWindowRefused,
			string(db.Engine())+": at and after expiry the same agent was refused with "+compat.ReasonCompatibilityExpired+" and "+outstanding.IntentID+" was reconciled to unresolved with its attempt abandoned",
			string(db.Engine())+": a manager on the database clock refused the transition that the controlled clock had already recorded as expired, so a recorded expiry was never overruled",
			string(db.Engine())+": a restarted manager judged the persisted transition start on the database clock, did not reset it, and refused at and after expiry",
			string(db.Engine())+": an undeclared pair was rejected with "+compat.ReasonPairUnsupported,
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CaseUPGA,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI, one management database process per engine",
		FaultClass:         faultInGuest,
		Engines:            "postgres, mysql",
		WhatItProves:       "The four hour window is bounded by the persisted transition start and by the database clock, and a recorded expiry is never overruled by a later clock read: inside the window an old agent is admitted only for heartbeats and for results of already issued work while its new claims are refused, at and after expiry compatibility is refused and the outstanding work is reconciled to unresolved, and an undeclared pair is rejected.",
		WhatItDoesNotProve: "Cross-release compatibility: no real old agent binary, no release artifact, no EL9 guest, and no claim that any version pair outside the recorded transition is supported or that in-flight work survives a real upgrade.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/UPG-A ./tests/t0",
		Observed:           observed,
	})
}
