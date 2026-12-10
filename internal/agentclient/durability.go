package agentclient

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentstore"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

const (
	observedInterrupted = "execution_interrupted"
	observedEvicted     = "evidence_evicted"
)

func deliverClaim(ctx context.Context, client agentv1.AgentChannelClient, agentID string, store *agentstore.Store, executor Executor, claimed *agentv1.ClaimResponse, out io.Writer) error {
	attemptID := claimed.GetAttemptId()
	fence := claimed.GetFence()

	record, found, err := store.Lookup(attemptID, fence)
	if err != nil {
		return err
	}
	if found {
		return redeliverRecord(ctx, client, store, agentID, record, out)
	}

	sequence, evicted, err := store.Evicted(attemptID, fence)
	if err != nil {
		return err
	}
	if evicted {
		return reportEviction(ctx, client, store, agentID, claimed, sequence, out)
	}
	return executeClaim(ctx, client, agentID, store, executor, claimed, out)
}

func redeliverRecord(ctx context.Context, client agentv1.AgentChannelClient, store *agentstore.Store, agentID string, record agentstore.Record, out io.Writer) error {
	acknowledged, err := store.Acknowledged(record.AttemptID, record.Fence)
	if err != nil {
		return err
	}
	if acknowledged {
		return nil
	}

	request, kept, err := store.PendingRequest(record.AttemptID, record.Fence)
	if err != nil {
		return err
	}
	switch record.State {
	case agentstore.StateResult:
		if !kept {
			return nil
		}
		return sendResult(ctx, client, store, agentID, request, out)
	case agentstore.StateExecuting:
		interrupted := interruptionRequest(record)
		if _, err := store.RecordResult(interrupted); err != nil {
			return err
		}
		return sendResult(ctx, client, store, agentID, interrupted, out)
	}
	return nil
}

func reportEviction(ctx context.Context, client agentv1.AgentChannelClient, store *agentstore.Store, agentID string, claimed *agentv1.ClaimResponse, sequence uint64, out io.Writer) error {
	return sendResult(ctx, client, store, agentID, evictionRequest(claimed, sequence), out)
}

func executeClaim(ctx context.Context, client agentv1.AgentChannelClient, agentID string, store *agentstore.Store, executor Executor, claimed *agentv1.ClaimResponse, out io.Writer) error {
	attemptID := claimed.GetAttemptId()
	fence := claimed.GetFence()

	ackCtx, cancelAck := context.WithTimeout(ctx, rpcTimeout)
	ack, err := client.Ack(ackCtx, &agentv1.AckRequest{AgentId: agentID, AttemptId: attemptID, Fence: fence})
	cancelAck()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	if !ack.GetAccepted() {
		fmt.Fprintf(out, "agent: attempt %s at fence %d is not held: %s\n", attemptID, fence, ack.GetReason())
		return nil
	}

	if _, err := store.Begin(attemptID, fence, claimed.GetEffect(), claimed.GetProbe()); err != nil {
		return err
	}

	renewCtx, stopRenewal := context.WithCancel(ctx)
	effectCtx, cancelEffect := context.WithCancel(ctx)
	defer cancelEffect()
	var lost atomic.Bool
	var cancelRequested atomic.Bool
	var renewal sync.WaitGroup
	renewal.Add(1)
	go func() {
		defer renewal.Done()
		renewLease(renewCtx, client, agentID, attemptID, fence, claimed.GetLeaseExpiresAt().AsTime(), &lost, &cancelRequested, cancelEffect, out)
	}()

	var worked Worked
	if claimed.GetCancelRequested() {
		cancelRequested.Store(true)
		worked = probeMeasuredState(ctx, executor, claimed)
	} else {
		worked = executor.Execute(effectCtx, claimed.GetEffect(), claimed.GetProbe())
	}

	stopRenewal()
	renewal.Wait()
	if cancelRequested.Load() && !claimed.GetCancelRequested() {
		fmt.Fprintf(out, "agent: the Manager cancelled attempt %s at fence %d; the effect is stopped\n", attemptID, fence)
		worked = probeMeasuredState(ctx, executor, claimed)
	}

	request := resultRequest(agentID, attemptID, fence, worked)
	if _, err := store.RecordResult(request); err != nil {
		return err
	}
	if lost.Load() {
		fmt.Fprintf(out, "agent: the lease on attempt %s at fence %d is gone; the result is kept for redelivery\n", attemptID, fence)
		return nil
	}
	return sendResult(ctx, client, store, agentID, request, out)
}

func probeMeasuredState(ctx context.Context, executor Executor, claimed *agentv1.ClaimResponse) Worked {
	probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	worked := executor.Observe(probeCtx, claimed.GetEffect(), claimed.GetProbe())
	worked.RefusalKind = ""
	return worked
}

func redeliverPending(ctx context.Context, client agentv1.AgentChannelClient, store *agentstore.Store, agentID string, out io.Writer) error {
	requests, err := store.Pending()
	if err != nil {
		return err
	}
	for _, request := range requests {
		acknowledged, err := store.Acknowledged(request.GetAttemptId(), request.GetFence())
		if err != nil {
			return err
		}
		if acknowledged {
			continue
		}
		fmt.Fprintf(out, "agent: redelivering the kept result of attempt %s at fence %d\n", request.GetAttemptId(), request.GetFence())
		if err := sendResult(ctx, client, store, agentID, request, out); err != nil {
			return err
		}
	}
	return nil
}

func sendResult(ctx context.Context, client agentv1.AgentChannelClient, store *agentstore.Store, agentID string, request *agentv1.ResultRequest, out io.Writer) error {
	watermark, err := store.Watermark()
	if err != nil {
		return err
	}
	request.AgentId = agentID
	request.EvictedThroughSeq = watermark

	backoff := initialBackoff
	for delivery := 1; delivery <= deliveryAttempts; delivery++ {
		callCtx, cancel := context.WithTimeout(ctx, rpcTimeout)
		response, err := client.Result(callCtx, request)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if !transient(err) {
				return err
			}
		} else if response.GetAccepted() {
			if err := store.Acknowledge(request.GetAttemptId(), request.GetFence(), response.GetReason()); err != nil {
				return err
			}
			fmt.Fprintf(out, "agent: attempt %s at fence %d recorded as %s\n", request.GetAttemptId(), request.GetFence(), response.GetReason())
			return nil
		} else if permanent(response.GetReason()) {
			if err := store.Acknowledge(request.GetAttemptId(), request.GetFence(), response.GetReason()); err != nil {
				return err
			}
			fmt.Fprintf(out, "agent: attempt %s at fence %d was refused: %s\n", request.GetAttemptId(), request.GetFence(), response.GetReason())
			return nil
		}
		if !wait(ctx, backoff) {
			return nil
		}
		backoff *= 2
		if backoff > maximumBackoff {
			backoff = maximumBackoff
		}
	}
	fmt.Fprintf(out, "agent: attempt %s at fence %d was not accepted after %d deliveries\n", request.GetAttemptId(), request.GetFence(), deliveryAttempts)
	return nil
}

func resultRequest(agentID, attemptID string, fence int64, worked Worked) *agentv1.ResultRequest {
	request := &agentv1.ResultRequest{
		AgentId:             agentID,
		AttemptId:           attemptID,
		Fence:               fence,
		Probe:               worked.Probe,
		ObservedState:       worked.ObservedState,
		MissingPrivileges:   worked.MissingPrivileges,
		Operation:           worked.Operation,
		Command:             worked.Command,
		MissingList:         worked.MissingList,
		EffectivePrivileges: worked.EffectivePrivileges,
		ExitStatus:          worked.ExitStatus,
		Stdout:              worked.Stdout,
		Stderr:              worked.Stderr,
		StdoutTruncated:     worked.StdoutTruncated,
		StderrTruncated:     worked.StderrTruncated,
	}
	if worked.RefusalKind != "" {
		request.Outcome = effect.OutcomeFailed
		request.RefusalKind = worked.RefusalKind
	} else {
		request.Outcome = effect.OutcomeObserved
	}
	return request
}

func interruptionRequest(record agentstore.Record) *agentv1.ResultRequest {
	return &agentv1.ResultRequest{
		AttemptId:     record.AttemptID,
		Fence:         record.Fence,
		Outcome:       effect.OutcomeObserved,
		Probe:         record.Probe,
		ObservedState: observedInterrupted,
	}
}

func evictionRequest(claimed *agentv1.ClaimResponse, sequence uint64) *agentv1.ResultRequest {
	return &agentv1.ResultRequest{
		AttemptId:         claimed.GetAttemptId(),
		Fence:             claimed.GetFence(),
		Outcome:           effect.OutcomeObserved,
		Probe:             claimed.GetProbe(),
		ObservedState:     observedEvicted,
		EvictedThroughSeq: sequence,
	}
}
