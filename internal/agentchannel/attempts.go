package agentchannel

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
)

const (
	actionClaim        = "attempt_claim"
	actionAck          = "attempt_ack"
	actionRenewLease   = "attempt_renew"
	actionResult       = "attempt_result"
	ReasonUnknownAgent = "agent_unknown"
	ReasonNoWork       = "no_work"
)

func (s *Server) Claim(ctx context.Context, request *agentv1.ClaimRequest) (*agentv1.ClaimResponse, error) {
	handshake := handshake{
		action:     actionClaim,
		agentID:    request.GetAgentId(),
		version:    request.GetAgentVersion(),
		epochSeen:  request.GetEpochSeen(),
		checkEpoch: true,
	}
	record, pairing, err := s.validateAgent(ctx, handshake)
	if err != nil {
		return nil, err
	}
	if pairing.reason != "" {
		return &agentv1.ClaimResponse{Reason: pairing.reason}, nil
	}
	if pairing.compatibility {
		s.recordRefusal(ctx, handshake, record, compat.ReasonWindowRefused)
		return &agentv1.ClaimResponse{Reason: compat.ReasonWindowRefused}, nil
	}

	claimed, err := s.attempts.Claim(ctx, attempt.ClaimInput{AgentID: record.agentID, Host: record.hostname})
	if err != nil {
		return nil, err
	}
	response := &agentv1.ClaimResponse{
		HasWork:         claimed.HasWork,
		Reason:          claimed.Reason,
		AttemptId:       claimed.AttemptID,
		Fence:           claimed.Fence,
		IntentId:        claimed.IntentID,
		TargetRef:       claimed.TargetRef,
		Probe:           claimed.Probe,
		EffectClass:     claimed.EffectClass,
		CancelRequested: claimed.CancelRequested,
	}
	if claimed.HasWork {
		response.Effect = &agentv1.Effect{
			Kind:   claimed.Effect.Kind,
			Unit:   claimed.Effect.Unit,
			Target: claimed.Effect.Target,
			Argv:   claimed.Effect.Argv,
			Stdin:  claimed.Effect.Stdin,
		}
		if !claimed.LeaseExpiresAt.IsZero() {
			response.LeaseExpiresAt = timestamppb.New(claimed.LeaseExpiresAt)
		}
	}
	if response.Reason == "" && !claimed.HasWork {
		response.Reason = ReasonNoWork
	}
	return response, nil
}

func (s *Server) Ack(ctx context.Context, request *agentv1.AckRequest) (*agentv1.AckResponse, error) {
	handshake := handshake{action: actionAck, agentID: request.GetAgentId()}
	record, pairing, err := s.validateAgent(ctx, handshake)
	if err != nil {
		return nil, err
	}
	if pairing.reason != "" {
		return &agentv1.AckResponse{Reason: pairing.reason}, nil
	}
	s.recordCompatibilityUse(ctx, record, handshake, pairing)

	decision, err := s.attempts.Ack(ctx, record.agentID, request.GetAttemptId(), request.GetFence())
	if err != nil {
		return nil, err
	}
	return &agentv1.AckResponse{Accepted: decision.Accepted, Reason: decision.Reason}, nil
}

func (s *Server) RenewLease(ctx context.Context, request *agentv1.RenewLeaseRequest) (*agentv1.RenewLeaseResponse, error) {
	handshake := handshake{action: actionRenewLease, agentID: request.GetAgentId()}
	record, pairing, err := s.validateAgent(ctx, handshake)
	if err != nil {
		return nil, err
	}
	if pairing.reason != "" {
		return &agentv1.RenewLeaseResponse{Reason: pairing.reason}, nil
	}
	s.recordCompatibilityUse(ctx, record, handshake, pairing)

	renewal, err := s.attempts.RenewLease(ctx, record.agentID, request.GetAttemptId(), request.GetFence())
	if err != nil {
		return nil, err
	}
	response := &agentv1.RenewLeaseResponse{Accepted: renewal.Accepted, Reason: renewal.Reason, CancelRequested: renewal.CancelRequested}
	if renewal.Accepted && !renewal.LeaseExpiresAt.IsZero() {
		response.LeaseExpiresAt = timestamppb.New(renewal.LeaseExpiresAt)
	}
	return response, nil
}

func (s *Server) Result(ctx context.Context, request *agentv1.ResultRequest) (*agentv1.ResultResponse, error) {
	handshake := handshake{action: actionResult, agentID: request.GetAgentId()}
	record, pairing, err := s.validateAgent(ctx, handshake)
	if err != nil {
		return nil, err
	}
	if pairing.reason != "" {
		return &agentv1.ResultResponse{Reason: pairing.reason}, nil
	}
	s.recordCompatibilityUse(ctx, record, handshake, pairing)

	decision, err := s.attempts.Result(ctx, attempt.ResultInput{
		AgentID:             record.agentID,
		AttemptID:           request.GetAttemptId(),
		Fence:               request.GetFence(),
		Outcome:             request.GetOutcome(),
		RefusalKind:         request.GetRefusalKind(),
		Probe:               request.GetProbe(),
		ObservedState:       request.GetObservedState(),
		MissingPrivileges:   request.GetMissingPrivileges(),
		EffectivePrivileges: request.GetEffectivePrivileges(),
		Operation:           request.GetOperation(),
		Command:             request.GetCommand(),
		MissingList:         request.GetMissingList(),
		ExitStatus:          request.GetExitStatus(),
		Stdout:              request.GetStdout(),
		Stderr:              request.GetStderr(),
		StdoutTruncated:     request.GetStdoutTruncated(),
		StderrTruncated:     request.GetStderrTruncated(),
		EvictedThroughSeq:   request.GetEvictedThroughSeq(),
	})
	if err != nil {
		return nil, err
	}
	return &agentv1.ResultResponse{Accepted: decision.Accepted, Reason: decision.Reason}, nil
}
