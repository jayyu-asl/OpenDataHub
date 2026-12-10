package agentclient

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentstore"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
)

type cancellingChannel struct {
	agentv1.AgentChannelClient

	mutex  sync.Mutex
	result *agentv1.ResultRequest
}

func (c *cancellingChannel) Ack(ctx context.Context, request *agentv1.AckRequest, options ...grpc.CallOption) (*agentv1.AckResponse, error) {
	return &agentv1.AckResponse{Accepted: true}, nil
}

func (c *cancellingChannel) RenewLease(ctx context.Context, request *agentv1.RenewLeaseRequest, options ...grpc.CallOption) (*agentv1.RenewLeaseResponse, error) {
	return &agentv1.RenewLeaseResponse{Accepted: true, CancelRequested: true, LeaseExpiresAt: timestamppb.New(time.Now().Add(time.Minute))}, nil
}

func (c *cancellingChannel) Result(ctx context.Context, request *agentv1.ResultRequest, options ...grpc.CallOption) (*agentv1.ResultResponse, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.result = request
	return &agentv1.ResultResponse{Accepted: true, Reason: "cancelled"}, nil
}

func (c *cancellingChannel) recorded() *agentv1.ResultRequest {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.result
}

func interruptibleRunner(executed chan struct{}, stopped chan struct{}) commandRunner {
	return func(ctx context.Context, _ []byte, path string, arguments ...string) (string, string, error) {
		if path != entry.SudoPath {
			return "inactive", "", nil
		}
		close(executed)
		<-ctx.Done()
		close(stopped)
		return "", "interrupted", ctx.Err()
	}
}

func testStore(t *testing.T) *agentstore.Store {
	t.Helper()
	store, err := agentstore.Open(agentstore.Options{StateDir: t.TempDir(), BufferEntries: 16})
	if err != nil {
		t.Fatalf("open the agent store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func claimedAttempt(cancelRequested bool) *agentv1.ClaimResponse {
	return &agentv1.ClaimResponse{
		HasWork:         true,
		AttemptId:       "attempt_1",
		Fence:           7,
		Probe:           effect.ProbeUnitActive,
		EffectClass:     "observe_first",
		Effect:          &agentv1.Effect{Kind: effect.KindUnitStart, Unit: "odh-namenode-nn1.service"},
		LeaseExpiresAt:  timestamppb.New(time.Now().Add(400 * time.Millisecond)),
		CancelRequested: cancelRequested,
	}
}

func TestTheAgentStopsTheRunningEffectWhenTheManagerReportsTheCancel(t *testing.T) {
	executed := make(chan struct{})
	stopped := make(chan struct{})
	executor := Executor{Admission: testAdmission(t), Run: interruptibleRunner(executed, stopped)}
	client := &cancellingChannel{}

	out := &strings.Builder{}
	if err := deliverClaim(context.Background(), client, "agent-1", testStore(t), executor, claimedAttempt(false), out); err != nil {
		t.Fatalf("deliver: %v", err)
	}

	select {
	case <-executed:
	default:
		t.Fatal("the declared effect was never attempted")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("the running effect was not interrupted when the cancel arrived")
	}

	recorded := client.recorded()
	if recorded == nil {
		t.Fatalf("the agent sent no result: %s", out.String())
	}
	if recorded.GetOutcome() != effect.OutcomeObserved {
		t.Fatalf("result outcome = %q, want an observation, never a refusal", recorded.GetOutcome())
	}
	if recorded.GetRefusalKind() != "" {
		t.Fatalf("result refusal kind = %q, want none: a cancelled effect is not a native failure", recorded.GetRefusalKind())
	}
	if recorded.GetProbe() != effect.ProbeUnitActive || recorded.GetObservedState() != effect.StateInactive {
		t.Fatalf("result = %+v, want the measured state after the stop", recorded)
	}
	if recorded.GetFence() != 7 || recorded.GetAttemptId() != "attempt_1" {
		t.Fatalf("result = %+v, want the attempt and its fence", recorded)
	}
}

func TestAClaimThatAlreadyCarriesTheCancelProbesWithoutEffecting(t *testing.T) {
	executed := make(chan struct{})
	stopped := make(chan struct{})
	executor := Executor{Admission: testAdmission(t), Run: interruptibleRunner(executed, stopped)}
	client := &cancellingChannel{}

	out := &strings.Builder{}
	if err := deliverClaim(context.Background(), client, "agent-1", testStore(t), executor, claimedAttempt(true), out); err != nil {
		t.Fatalf("deliver: %v", err)
	}

	select {
	case <-executed:
		t.Fatal("the agent applied an effect that was already cancelled")
	default:
	}

	recorded := client.recorded()
	if recorded == nil {
		t.Fatalf("the agent sent no result: %s", out.String())
	}
	if recorded.GetOutcome() != effect.OutcomeObserved || recorded.GetObservedState() != effect.StateInactive {
		t.Fatalf("result = %+v, want the measured state of a cancelled claim", recorded)
	}
}
