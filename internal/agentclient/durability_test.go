package agentclient

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentstore"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
)

type fakeChannel struct {
	mu sync.Mutex

	acks    []*agentv1.AckRequest
	results []*agentv1.ResultRequest

	ackAccepted    bool
	resultAccepted bool
	resultReason   string
	outages        int
}

func (f *fakeChannel) Enroll(context.Context, *agentv1.EnrollRequest, ...grpc.CallOption) (*agentv1.EnrollResponse, error) {
	return nil, status.Error(codes.Unimplemented, "not used")
}

func (f *fakeChannel) Hello(context.Context, *agentv1.HelloRequest, ...grpc.CallOption) (*agentv1.HelloResponse, error) {
	return nil, status.Error(codes.Unimplemented, "not used")
}

func (f *fakeChannel) Heartbeat(context.Context, *agentv1.HeartbeatRequest, ...grpc.CallOption) (*agentv1.HeartbeatResponse, error) {
	return nil, status.Error(codes.Unimplemented, "not used")
}

func (f *fakeChannel) Renew(context.Context, *agentv1.RenewRequest, ...grpc.CallOption) (*agentv1.RenewResponse, error) {
	return nil, status.Error(codes.Unimplemented, "not used")
}

func (f *fakeChannel) Claim(context.Context, *agentv1.ClaimRequest, ...grpc.CallOption) (*agentv1.ClaimResponse, error) {
	return nil, status.Error(codes.Unimplemented, "not used")
}

func (f *fakeChannel) Ack(_ context.Context, in *agentv1.AckRequest, _ ...grpc.CallOption) (*agentv1.AckResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acks = append(f.acks, in)
	return &agentv1.AckResponse{Accepted: f.ackAccepted}, nil
}

func (f *fakeChannel) RenewLease(context.Context, *agentv1.RenewLeaseRequest, ...grpc.CallOption) (*agentv1.RenewLeaseResponse, error) {
	return &agentv1.RenewLeaseResponse{Accepted: true}, nil
}

func (f *fakeChannel) Result(_ context.Context, in *agentv1.ResultRequest, _ ...grpc.CallOption) (*agentv1.ResultResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outages > 0 {
		f.outages--
		return nil, status.Error(codes.Unavailable, "the manager is not reachable")
	}
	f.results = append(f.results, in)
	reason := f.resultReason
	if reason == "" && f.resultAccepted {
		reason = "completed"
	}
	return &agentv1.ResultResponse{Accepted: f.resultAccepted, Reason: reason}, nil
}

func (f *fakeChannel) sent() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.acks), len(f.results)
}

func (f *fakeChannel) lastResult() *agentv1.ResultRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.results) == 0 {
		return nil
	}
	return f.results[len(f.results)-1]
}

type executionCounter struct {
	mu        sync.Mutex
	executed  int
	admission privilege.Admission
}

func (c *executionCounter) executor() Executor {
	return Executor{Admission: c.admission, Run: func(_ context.Context, _ []byte, path string, arguments ...string) (string, string, error) {
		if path != entry.SudoPath {
			return "active", "", nil
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.executed++
		return "", "", nil
	}}
}

func (c *executionCounter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.executed
}

func claimFor(attemptID string, fence int64) *agentv1.ClaimResponse {
	return &agentv1.ClaimResponse{
		HasWork:   true,
		AttemptId: attemptID,
		Fence:     fence,
		Effect:    &agentv1.Effect{Kind: agentv1.EffectKind_EFFECT_KIND_UNIT_START, Unit: "odh-namenode-nn1.service"},
		Probe:     "unit_active",
	}
}

func openDurableStore(t *testing.T, stateDir string, capacity int) *agentstore.Store {
	t.Helper()

	store, err := agentstore.Open(agentstore.Options{StateDir: stateDir, BufferEntries: capacity})
	if err != nil {
		t.Fatalf("open the store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func pendingResult(t *testing.T, store *agentstore.Store, attemptID string, fence int64) {
	t.Helper()

	if _, err := store.Begin(attemptID, fence, claimFor(attemptID, fence).GetEffect(), "unit_active"); err != nil {
		t.Fatalf("record the execution: %v", err)
	}
	if _, err := store.RecordResult(&agentv1.ResultRequest{
		AgentId:       "agent-1",
		AttemptId:     attemptID,
		Fence:         fence,
		Outcome:       "observed",
		Probe:         "unit_active",
		ObservedState: "active",
	}); err != nil {
		t.Fatalf("record the result: %v", err)
	}
}

func TestAPendingResultSurvivesARestartAndIsDeliveredOnce(t *testing.T) {
	stateDir := t.TempDir()
	crashed := openDurableStore(t, stateDir, 1024)
	pendingResult(t, crashed, "attempt-1", 1)
	if err := crashed.Close(); err != nil {
		t.Fatalf("close the crashed store: %v", err)
	}

	store := openDurableStore(t, stateDir, 1024)
	channel := &fakeChannel{resultAccepted: true}
	if err := redeliverPending(context.Background(), channel, store, "agent-1", io.Discard); err != nil {
		t.Fatalf("redeliver the pending results: %v", err)
	}

	acks, results := channel.sent()
	if results != 1 || acks != 0 {
		t.Fatalf("acks = %d, results = %d, want the kept result once without a new claim", acks, results)
	}
	sent := channel.lastResult()
	if sent.GetAttemptId() != "attempt-1" || sent.GetFence() != 1 || sent.GetObservedState() != "active" || sent.GetAgentId() != "agent-1" {
		t.Fatalf("redelivered result = %+v", sent)
	}
	if acknowledged, err := store.Acknowledged("attempt-1", 1); err != nil || !acknowledged {
		t.Fatalf("acknowledged = %v, %v, want the accepted result acknowledged", acknowledged, err)
	}
	if pending, err := store.Pending(); err != nil || len(pending) != 0 {
		t.Fatalf("pending after the acceptance = %v, %v", pending, err)
	}

	if err := redeliverPending(context.Background(), channel, store, "agent-1", io.Discard); err != nil {
		t.Fatalf("redeliver the pending results again: %v", err)
	}
	if _, results := channel.sent(); results != 1 {
		t.Fatalf("results = %d, want an acknowledged result not to be sent again", results)
	}
}

func TestAClaimForARecordedAttemptIsNotExecutedAgain(t *testing.T) {
	store := openDurableStore(t, t.TempDir(), 1024)
	pendingResult(t, store, "attempt-1", 1)
	channel := &fakeChannel{resultAccepted: true}
	executions := &executionCounter{admission: testAdmission(t)}

	if err := deliverClaim(context.Background(), channel, "agent-1", store, executions.executor(), claimFor("attempt-1", 1), io.Discard); err != nil {
		t.Fatalf("deliver the recorded attempt: %v", err)
	}

	if executions.count() != 0 {
		t.Fatalf("executed %d times, want the recorded attempt not to run again", executions.count())
	}
	acks, results := channel.sent()
	if acks != 0 || results != 1 {
		t.Fatalf("acks = %d, results = %d, want the kept result redelivered", acks, results)
	}
	if acknowledged, err := store.Acknowledged("attempt-1", 1); err != nil || !acknowledged {
		t.Fatalf("acknowledged = %v, %v, want the redelivered result accepted once", acknowledged, err)
	}
}

func TestAnAcknowledgedAttemptIsNeitherExecutedNorReportedAgain(t *testing.T) {
	store := openDurableStore(t, t.TempDir(), 1024)
	pendingResult(t, store, "attempt-1", 1)
	channel := &fakeChannel{resultAccepted: true}
	executions := &executionCounter{admission: testAdmission(t)}

	if err := deliverClaim(context.Background(), channel, "agent-1", store, executions.executor(), claimFor("attempt-1", 1), io.Discard); err != nil {
		t.Fatalf("deliver the recorded attempt: %v", err)
	}
	if err := deliverClaim(context.Background(), channel, "agent-1", store, executions.executor(), claimFor("attempt-1", 1), io.Discard); err != nil {
		t.Fatalf("deliver the acknowledged attempt: %v", err)
	}

	if executions.count() != 0 {
		t.Fatalf("executed %d times, want none", executions.count())
	}
	if _, results := channel.sent(); results != 1 {
		t.Fatalf("results = %d, want one accepted result", results)
	}
}

func TestAnInterruptedExecutionIsReportedWithoutRunningAgain(t *testing.T) {
	store := openDurableStore(t, t.TempDir(), 1024)
	if _, err := store.Begin("attempt-1", 1, claimFor("attempt-1", 1).GetEffect(), "unit_active"); err != nil {
		t.Fatalf("record the execution: %v", err)
	}
	channel := &fakeChannel{resultAccepted: true}
	executions := &executionCounter{admission: testAdmission(t)}

	if err := deliverClaim(context.Background(), channel, "agent-1", store, executions.executor(), claimFor("attempt-1", 1), io.Discard); err != nil {
		t.Fatalf("deliver the interrupted attempt: %v", err)
	}

	if executions.count() != 0 {
		t.Fatalf("executed %d times, want the recorded attempt not to run again", executions.count())
	}
	sent := channel.lastResult()
	if sent.GetObservedState() != "execution_interrupted" || sent.GetProbe() != "unit_active" {
		t.Fatalf("reported result = %+v, want the interruption evidence", sent)
	}
	if acknowledged, err := store.Acknowledged("attempt-1", 1); err != nil || !acknowledged {
		t.Fatalf("acknowledged = %v, %v", acknowledged, err)
	}
}

func TestAClaimForAnEvictedAttemptIsNotExecutedAndCarriesTheWatermark(t *testing.T) {
	store := openDurableStore(t, t.TempDir(), 1)
	pendingResult(t, store, "attempt-1", 1)
	pendingResult(t, store, "attempt-2", 1)

	channel := &fakeChannel{resultAccepted: true}
	executions := &executionCounter{admission: testAdmission(t)}
	if err := deliverClaim(context.Background(), channel, "agent-1", store, executions.executor(), claimFor("attempt-1", 1), io.Discard); err != nil {
		t.Fatalf("deliver the evicted attempt: %v", err)
	}

	if executions.count() != 0 {
		t.Fatalf("executed %d times, want an evicted attempt not to run again", executions.count())
	}
	sent := channel.lastResult()
	if sent.GetObservedState() != "evidence_evicted" || sent.GetEvictedThroughSeq() != 1 {
		t.Fatalf("reported result = %+v, want the eviction announced with watermark 1", sent)
	}
	if _, found, err := store.Lookup("attempt-1", 1); err != nil || found {
		t.Fatalf("the evicted attempt = %v, %v, want no record", found, err)
	}
	if err := deliverClaim(context.Background(), channel, "agent-1", store, executions.executor(), claimFor("attempt-1", 1), io.Discard); err != nil {
		t.Fatalf("deliver the evicted attempt again: %v", err)
	}
	if _, results := channel.sent(); results != 2 {
		t.Fatalf("results = %d, want the eviction announced on every claim", results)
	}
	if executions.count() != 0 {
		t.Fatalf("executed %d times, want none", executions.count())
	}
}

func TestAPermanentlyRefusedResultIsFinal(t *testing.T) {
	store := openDurableStore(t, t.TempDir(), 1024)
	pendingResult(t, store, "attempt-1", 1)
	channel := &fakeChannel{resultReason: "authority_lost"}

	if err := deliverClaim(context.Background(), channel, "agent-1", store, (&executionCounter{admission: testAdmission(t)}).executor(), claimFor("attempt-1", 1), io.Discard); err != nil {
		t.Fatalf("deliver the recorded attempt: %v", err)
	}

	if _, results := channel.sent(); results != 1 {
		t.Fatalf("results = %d, want a single refused delivery", results)
	}
	if acknowledged, err := store.Acknowledged("attempt-1", 1); err != nil || !acknowledged {
		t.Fatalf("acknowledged = %v, %v, want the refusal marked final", acknowledged, err)
	}
	if pending, err := store.Pending(); err != nil || len(pending) != 0 {
		t.Fatalf("pending = %v, %v, want the refused result marked final", pending, err)
	}
}

func TestATransientFailureKeepsTheResultPending(t *testing.T) {
	store := openDurableStore(t, t.TempDir(), 1024)
	pendingResult(t, store, "attempt-1", 1)
	channel := &fakeChannel{resultAccepted: true, outages: deliveryAttempts}

	if err := deliverClaim(context.Background(), channel, "agent-1", store, (&executionCounter{admission: testAdmission(t)}).executor(), claimFor("attempt-1", 1), io.Discard); err != nil {
		t.Fatalf("deliver the recorded attempt: %v", err)
	}

	pending, err := store.Pending()
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %v, %v, want the result kept", pending, err)
	}
	if acknowledged, err := store.Acknowledged("attempt-1", 1); err != nil || acknowledged {
		t.Fatalf("acknowledged = %v, %v, want nothing marked final", acknowledged, err)
	}
}

func TestAnEpochNotHeldRefusalKeepsTheResultPending(t *testing.T) {
	store := openDurableStore(t, t.TempDir(), 1024)
	pendingResult(t, store, "attempt-1", 1)
	channel := &fakeChannel{resultReason: "epoch_not_held"}

	if err := deliverClaim(context.Background(), channel, "agent-1", store, (&executionCounter{admission: testAdmission(t)}).executor(), claimFor("attempt-1", 1), io.Discard); err != nil {
		t.Fatalf("deliver the recorded attempt: %v", err)
	}

	if _, results := channel.sent(); results != deliveryAttempts {
		t.Fatalf("results = %d, want the refusal retried %d times against the active controller", results, deliveryAttempts)
	}
	if acknowledged, err := store.Acknowledged("attempt-1", 1); err != nil || acknowledged {
		t.Fatalf("acknowledged = %v, %v, want nothing marked final", acknowledged, err)
	}
	if pending, err := store.Pending(); err != nil || len(pending) != 1 {
		t.Fatalf("pending = %v, %v, want the result kept for the next session", pending, err)
	}
}

func TestAPolicyRefusalReportsTheOperationTheCommandAndTheMissingList(t *testing.T) {
	store := openDurableStore(t, t.TempDir(), 1024)
	channel := &fakeChannel{ackAccepted: true, resultAccepted: true}
	executor := Executor{
		Admission: testAdmission(t),
		Run: func(_ context.Context, _ []byte, _ string, arguments ...string) (string, string, error) {
			denial := errors.New("sudo: a password is required")
			return "", denial.Error(), denial
		},
	}

	if err := deliverClaim(context.Background(), channel, "agent-1", store, executor, claimFor("attempt-9", 1), io.Discard); err != nil {
		t.Fatalf("deliver the refused claim: %v", err)
	}

	sent := channel.lastResult()
	if sent.GetOutcome() != effect.OutcomeFailed || sent.GetRefusalKind() != effect.RefusalPolicyRefused {
		t.Fatalf("result = %+v, want a failed policy refusal", sent)
	}
	if sent.GetOperation() != "unit_start" {
		t.Fatalf("operation = %q, want unit_start", sent.GetOperation())
	}
	if sent.GetCommand() != "/usr/bin/systemctl start odh-namenode-nn1.service" {
		t.Fatalf("command = %q, want the literal entry the Agent ran", sent.GetCommand())
	}
	if sent.GetMissingList() != "odh-agent" {
		t.Fatalf("missing list = %q, want the list the entry belongs to", sent.GetMissingList())
	}
	if len(sent.GetMissingPrivileges()) != 1 || sent.GetMissingPrivileges()[0] != sent.GetCommand() {
		t.Fatalf("missing privileges = %+v, want the literal command line", sent.GetMissingPrivileges())
	}
}

func TestOnlyAPermanentRefusalEndsAResult(t *testing.T) {
	if permanent("epoch_not_held") {
		t.Fatal("epoch_not_held is treated as permanent: a standby refusal would drop the kept result")
	}
	for _, reason := range []string{"authority_lost", "unknown_attempt", "invalid_result", "agent_unknown", "certificate_unknown", "agent_mismatch", "epoch_stale", "epoch_unknown", "evidence_evicted"} {
		if !permanent(reason) {
			t.Fatalf("%s is not treated as permanent", reason)
		}
	}
}

func TestTheEffectivePrivilegesReadReachesTheManagerAsAReport(t *testing.T) {
	store := openDurableStore(t, t.TempDir(), 1024)
	channel := &fakeChannel{ackAccepted: true, resultAccepted: true}
	executor := Executor{Run: func(_ context.Context, _ []byte, path string, arguments ...string) (string, string, error) {
		if path != entry.SudoPath || strings.Join(arguments, " ") != "-n -l" {
			return "", "", errors.New("the read ran another command")
		}
		return "User odh-agent may run the following commands on node-a:\n    (root) NOPASSWD: /usr/bin/systemctl start odh-datanode-*.service\n", "", nil
	}}

	claim := &agentv1.ClaimResponse{
		HasWork:   true,
		AttemptId: "attempt-preflight",
		Fence:     1,
		Effect:    &agentv1.Effect{Kind: agentv1.EffectKind_EFFECT_KIND_PRIVILEGE_LIST},
		Probe:     effect.ProbeEffectivePrivileges,
	}
	if err := deliverClaim(context.Background(), channel, "agent-1", store, executor, claim, io.Discard); err != nil {
		t.Fatalf("deliver the effective privileges read: %v", err)
	}

	sent := channel.lastResult()
	if sent.GetOutcome() != effect.OutcomeObserved || sent.GetRefusalKind() != "" {
		t.Fatalf("result = %+v, want an observed report", sent)
	}
	if sent.GetObservedState() != effect.StateListed {
		t.Fatalf("observed state = %q, want %q", sent.GetObservedState(), effect.StateListed)
	}
	if len(sent.GetEffectivePrivileges()) != 1 || sent.GetEffectivePrivileges()[0] != "/usr/bin/systemctl start odh-datanode-*.service" {
		t.Fatalf("effective privileges = %+v, want the granted command", sent.GetEffectivePrivileges())
	}
}

func TestAWorkedCommandReachesTheManagerWithItsStatusAndItsOutput(t *testing.T) {
	worked := Worked{
		Probe:           effect.ProbeCommandCompleted,
		ObservedState:   effect.StateCompleted,
		ExitStatus:      3,
		Stdout:          []byte("half\ndone\n"),
		Stderr:          []byte("unit not found\n"),
		StdoutTruncated: true,
	}

	request := resultRequest("agent-1", "attempt-7", 2, worked)
	if request.GetOutcome() != effect.OutcomeObserved || request.GetRefusalKind() != "" {
		t.Fatalf("request = %+v, want the command's own answer rather than a refusal", request)
	}
	if request.GetExitStatus() != 3 {
		t.Fatalf("exit status = %d, want the status the command exited with", request.GetExitStatus())
	}
	if string(request.GetStdout()) != "half\ndone\n" || string(request.GetStderr()) != "unit not found\n" {
		t.Fatalf("request output = %q / %q, want what the command wrote", request.GetStdout(), request.GetStderr())
	}
	if !request.GetStdoutTruncated() || request.GetStderrTruncated() {
		t.Fatalf("request truncation = %v / %v, want only the stream the agent cut marked", request.GetStdoutTruncated(), request.GetStderrTruncated())
	}
}
