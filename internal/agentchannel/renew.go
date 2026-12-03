package agentchannel

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"fmt"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	actionRenew  = "agent_renew"
	stateRenewed = "renewed"
)

func (s *Server) Renew(ctx context.Context, request *agentv1.RenewRequest) (*agentv1.RenewResponse, error) {
	record, found := agentRecordFrom(ctx)
	if !found {
		return refusedRenew(s.epochValue(), ReasonCertificateUnknown), nil
	}
	handshake := handshake{action: actionRenew, agentID: request.GetAgentId()}
	if record.agentID != request.GetAgentId() {
		s.recordRefusal(ctx, handshake, record, ReasonAgentMismatch)
		return refusedRenew(s.epochValue(), ReasonAgentMismatch), nil
	}
	if s.epoch == nil || !s.epoch.Holds() {
		s.recordRefusal(ctx, handshake, record, ReasonEpochNotHeld)
		return refusedRenew(s.epochValue(), ReasonEpochNotHeld), nil
	}

	csr, err := parseRequest(request.GetCsrPem())
	if err != nil {
		s.recordRefusal(ctx, handshake, record, ReasonInvalidCSR)
		return refusedRenew(s.epochValue(), ReasonInvalidCSR), nil
	}
	if !s.now().Before(record.notAfter) {
		s.recordRefusal(ctx, handshake, record, ReasonCertificateExpired)
		return refusedRenew(s.epochValue(), ReasonCertificateExpired), nil
	}
	publicKey, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		s.recordRefusal(ctx, handshake, record, ReasonInvalidCSR)
		return refusedRenew(s.epochValue(), ReasonInvalidCSR), nil
	}

	var response *agentv1.RenewResponse
	err = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		leaf, err := signAgentCertificate(s.identity, s.now(), record.agentID, publicKey)
		if err != nil {
			return err
		}
		if err := insertCertificate(ctx, tx, s.engine, record.hostID, record.agentID, leaf.Certificate, leaf.Issuer.Generation); err != nil {
			return err
		}
		if err := supersedeCertificates(ctx, tx, s.engine, record.agentID, leaf.Serial); err != nil {
			return err
		}
		if err := audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           agentActor,
			Effective:       record.agentID,
			Scope:           record.cluster,
			Action:          actionRenew,
			ObjectType:      objectHost,
			ObjectID:        record.hostID,
			PrevState:       stateEnrolled,
			NewState:        stateRenewed,
			ControllerEpoch: s.epochValue(),
			Detail: map[string]any{
				"agent_id":        record.agentID,
				"serial":          leaf.Serial,
				"generation":      leaf.Issuer.Generation,
				"previous_serial": certificateSerialFrom(ctx),
			},
		}); err != nil {
			return err
		}

		response = &agentv1.RenewResponse{
			Accepted:       true,
			Epoch:          s.epochValue(),
			CertificatePem: string(encodeCertificatePEM(leaf.Certificate)),
			ChainPem:       s.chainPEM(),
			NotAfter:       leaf.Certificate.NotAfter.Unix(),
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("agentchannel: cannot renew the agent certificate: %w", err)
	}
	return response, nil
}

func supersedeCertificates(ctx context.Context, tx *sql.Tx, engine store.Engine, agentID, serial string) error {
	query := store.Bind(engine, "UPDATE agent_certificate SET superseded_at = CURRENT_TIMESTAMP(6) WHERE agent_id = ? AND serial <> ? AND superseded_at IS NULL")
	if _, err := tx.ExecContext(ctx, query, agentID, serial); err != nil {
		return fmt.Errorf("agentchannel: cannot supersede the previous certificate: %w", err)
	}
	return nil
}

func certificateSerialFrom(ctx context.Context) string {
	certificate := certificateFrom(ctx)
	if certificate == nil {
		return ""
	}
	return certificate.SerialNumber.String()
}

func refusedRenew(epoch int64, reason string) *agentv1.RenewResponse {
	return &agentv1.RenewResponse{Accepted: false, Epoch: epoch, Reason: reason}
}
