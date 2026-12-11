package seamb_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentstore"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type patroniStub struct {
	address  string
	mu       sync.Mutex
	requests int
	release  chan struct{}
	stopped  chan struct{}
}

func startPatroniStub(t *testing.T) *patroniStub {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the Patroni probe: %v", err)
	}
	stub := &patroniStub{address: listener.Addr().String(), release: make(chan struct{}), stopped: make(chan struct{})}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		stub.mu.Lock()
		stub.requests++
		first := stub.requests == 1
		stub.mu.Unlock()
		if first {
			select {
			case <-stub.release:
			case <-time.After(30 * time.Second):
			}
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"role":"leader"}`))
	})}
	go func() {
		defer close(stub.stopped)
		_ = server.Serve(listener)
	}()
	t.Cleanup(func() {
		_ = server.Close()
		<-stub.stopped
	})
	return stub
}

func (s *patroniStub) environment() string {
	return agentclient.PatroniAddressEnv + "=http://" + s.address + "/patroni"
}

func (s *patroniStub) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

func (s *patroniStub) letFinish() {
	select {
	case <-s.release:
	default:
		close(s.release)
	}
}

func singleAttemptState(t *testing.T, db *store.DB, operationID string) string {
	t.Helper()

	var state string
	query := db.Rebind("SELECT a.state FROM attempt a JOIN target_intent t ON t.intent_id = a.intent_id JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, operationID).Scan(&state); err != nil {
		return ""
	}
	return state
}

func TestAKilledAgentRedeliversItsResultWithoutASecondExecution(t *testing.T) {
	controllerBinary := build(t, "controller")
	agentBinary := build(t, "agent")

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		patroni := startPatroniStub(t)
		f := newFixture(t, database.DSN)
		manager := f.startManager(t, controllerBinary, f.config(t))
		waitForChannel(t, f, manager, f.agentAddress)

		db := openDatabase(t, database.DSN)
		ready := provision(t, db, f)
		agent := start(t, agentBinary, []string{"run", "--config", ready.agentConfig}, []string{patroni.environment()})
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("agent log:\n%s", agent.output())
				t.Logf("manager log:\n%s", manager.output())
			}
		})
		state := agentState(t, ready.agentDir)
		waitForEnrollment(t, db, ready.host.HostID, state.AgentID)

		submitted := ready.submit(t, "seam-b-redelivery", refusalNativeTarget, "patroni_leader")

		waitFor(t, "the native effect to reach the Patroni probe", func() bool {
			return patroni.count() == 1
		})
		manager.terminate(t)
		patroni.letFinish()

		waitFor(t, "the agent to keep the unaccepted result", func() bool {
			source := agent.output()
			return agent.exited() || strings.Contains(source, "was not accepted after") || strings.Contains(source, "kept for redelivery")
		})
		agent.terminate(t)

		if got := singleAttemptState(t, db, submitted.ID); got != "acked" {
			t.Fatalf("attempt state = %q, want the result never accepted", got)
		}
		if n := count(t, db, "SELECT count(*) FROM observation"); n != 0 {
			t.Fatalf("observations = %d, want no recorded result before the restart", n)
		}

		store, err := agentstore.Open(agentstore.Options{StateDir: ready.agentDir, BufferEntries: 1024})
		if err != nil {
			t.Fatalf("open the kept agent store: %v", err)
		}
		kept, err := store.Pending()
		if err != nil {
			t.Fatalf("read the kept results: %v", err)
		}
		if len(kept) != 1 || kept[0].GetObservedState() != "leader" {
			t.Fatalf("kept results = %v, want the executed observation", kept)
		}
		if err := store.Close(); err != nil {
			t.Fatalf("close the kept agent store: %v", err)
		}

		source, err := os.ReadFile(filepath.Join(ready.agentDir, agentstore.FileName))
		if err != nil {
			t.Fatalf("read the agent store: %v", err)
		}
		keyPEM, err := os.ReadFile(filepath.Join(ready.agentDir, "agent.key"))
		if err != nil {
			t.Fatalf("read the agent key: %v", err)
		}
		for _, marker := range [][]byte{[]byte("PRIVATE KEY"), keyPEM} {
			if bytes.Contains(source, marker) {
				t.Fatalf("the agent store holds private key material")
			}
		}

		manager = f.startManager(t, controllerBinary, f.config(t))
		waitForChannel(t, f, manager, f.agentAddress)
		agent = start(t, agentBinary, []string{"run", "--config", ready.agentConfig}, []string{patroni.environment()})

		waitFor(t, "the redelivered result to be recorded", func() bool {
			return singleAttemptState(t, db, submitted.ID) == "result_received"
		})
		waitFor(t, "the completed operation", func() bool {
			return unfinishedIntents(t, db, submitted.ID) == 0
		})

		if got := patroni.count(); got != 1 {
			t.Fatalf("native executions = %d, want the recorded effect not to run again", got)
		}
		if n := count(t, db, "SELECT count(*) FROM observation"); n != 1 {
			t.Fatalf("observations = %d, want the single redelivered observation", n)
		}
		detail, err := ready.operations.Get(context.Background(), clusterName, submitted.ID)
		if err != nil {
			t.Fatalf("read the operation: %v", err)
		}
		if detail.State != "completed" {
			t.Fatalf("operation state = %s, want completed", detail.State)
		}
		intent := detail.Steps[0].Intents[0]
		if intent.State != "completed" || len(intent.Attempts) != 1 || intent.Attempts[0].State != "result_received" {
			t.Fatalf("intent = %+v, want one recorded result", intent)
		}
	})
}
