package delivery_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func TestTheSixActivationStatesCarryTheStoredAndWiredNames(t *testing.T) {
	states := []struct {
		state delivery.State
		name  string
	}{
		{delivery.StateDownloaded, "downloaded"},
		{delivery.StateVerified, "verified"},
		{delivery.StateDistributedStaged, "distributed_staged"},
		{delivery.StateSelectedActive, "selected_active"},
		{delivery.StateActuallyRunning, "actually_running"},
		{delivery.StateValidated, "validated"},
	}
	for _, test := range states {
		encoded, err := json.Marshal(test.state)
		if err != nil {
			t.Fatalf("encode the state %q: %v", test.name, err)
		}
		if string(encoded) != `"`+test.name+`"` {
			t.Fatalf("the state %q encodes as %s, want the stored name", test.name, encoded)
		}
		parsed, err := delivery.ParseState(test.name)
		if err != nil {
			t.Fatalf("parse the stored state %q: %v", test.name, err)
		}
		if parsed != test.state {
			t.Fatalf("the stored state %q parsed as %q, want %q", test.name, parsed, test.state)
		}
	}
}

func TestAnUnknownActivationStateIsRefusedWhenParsed(t *testing.T) {
	if _, err := delivery.ParseState("installed"); !errors.Is(err, delivery.ErrUnknownState) {
		t.Fatalf("parse of the unknown state = %v, want %v", err, delivery.ErrUnknownState)
	}
}

func TestAnUnknownActivationStateIsRefusedWhenDecodedFromJSON(t *testing.T) {
	var state delivery.State
	if err := json.Unmarshal([]byte(`"installed"`), &state); !errors.Is(err, delivery.ErrUnknownState) {
		t.Fatalf("decode of the unknown state = %v, want %v", err, delivery.ErrUnknownState)
	}
}

func TestAnUnknownActivationStateIsRefusedWhenScannedFromAStoredValue(t *testing.T) {
	for _, stored := range []any{"installed", []byte("installed")} {
		var state delivery.State
		if err := state.Scan(stored); !errors.Is(err, delivery.ErrUnknownState) {
			t.Fatalf("scan of the stored value %T(%v) = %v, want %v", stored, stored, err, delivery.ErrUnknownState)
		}
	}
}

func TestAnUnknownActivationStateIsRefusedWhenScannedFromADatabaseRow(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		var state delivery.State
		err := db.SQL().QueryRowContext(context.Background(), db.Rebind("SELECT ?"), "installed").Scan(&state)
		if !errors.Is(err, delivery.ErrUnknownState) {
			t.Fatalf("scan of the stored row = %v, want %v", err, delivery.ErrUnknownState)
		}
	})
}
