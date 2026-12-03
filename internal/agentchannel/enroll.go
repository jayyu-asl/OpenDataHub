package agentchannel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/store"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
)

const (
	actionEnroll    = "agent_enroll"
	actionHello     = "agent_hello"
	actionHeartbeat = "agent_heartbeat"

	objectHost    = "host"
	stateEnrolled = "enrolled"
	stateDenied   = "denied"
	stateRefused  = "refused"
	unknownScope  = "inventory"
	unknownObject = "unknown"
	agentActor    = "agent"

	stateRevoked       = "revoked"
	customerGeneration = 0
)

var ErrAdmittedCertificate = errors.New("agentchannel: the presented certificate is not admitted")

func hasClientAuth(certificate *x509.Certificate) bool {
	for _, usage := range certificate.ExtKeyUsage {
		if usage == x509.ExtKeyUsageClientAuth || usage == x509.ExtKeyUsageAny {
			return true
		}
	}
	return false
}

type enrollDenial struct {
	reason  string
	hostID  string
	cluster string
}

func (d enrollDenial) Error() string {
	return d.reason
}

func (s *Server) Enroll(ctx context.Context, request *agentv1.EnrollRequest) (*agentv1.EnrollResponse, error) {
	token := trimmed(request.GetToken())
	hostname := trimmed(request.GetHostname())
	fingerprint := trimmed(request.GetSshHostKeyFingerprint())
	if token == "" || hostname == "" || fingerprint == "" {
		denial := enrollDenial{reason: ReasonUnknownToken}
		s.recordEnrollDenial(ctx, denial)
		return refusedEnroll(s.epochValue(), denial.reason), nil
	}

	var csr *x509.CertificateRequest
	var presented *x509.Certificate
	var presentedIssuer string
	var err error
	if trimmed(request.GetCsrPem()) != "" {
		csr, err = parseRequest(request.GetCsrPem())
		if err != nil {
			denial := enrollDenial{reason: ReasonInvalidCSR}
			s.recordEnrollDenial(ctx, denial)
			return refusedEnroll(s.epochValue(), denial.reason), nil
		}
	} else {
		presented, presentedIssuer, err = s.admittedCertificate(request.GetCertificatePem())
		if err != nil {
			denial := enrollDenial{reason: ReasonCertificateInvalid}
			s.recordEnrollDenial(ctx, denial)
			return refusedEnroll(s.epochValue(), denial.reason), nil
		}
	}

	agentID, err := randomAgentID()
	if err != nil {
		return nil, err
	}

	var response *agentv1.EnrollResponse
	denial := enrollDenial{}
	err = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if !s.epoch.Holds() {
			denial = enrollDenial{reason: ReasonEpochNotHeld}
			return denial
		}

		record, found, err := readToken(ctx, tx, s.engine, token)
		if err != nil {
			return err
		}
		if !found {
			denial = enrollDenial{reason: ReasonUnknownToken}
			return denial
		}
		denial.hostID = record.hostID
		denial.cluster = record.cluster
		switch {
		case record.used:
			denial.reason = ReasonTokenUsed
			return denial
		case record.expired:
			denial.reason = ReasonTokenExpired
			return denial
		}

		used, err := consumeToken(ctx, tx, s.engine, token)
		if err != nil {
			return err
		}
		if used != 1 {
			denial.reason = ReasonTokenUsed
			return denial
		}

		switch {
		case record.dnsName != hostname:
			denial.reason = ReasonHostnameMismatch
			return denial
		case record.fingerprint != fingerprint:
			denial.reason = ReasonFingerprintMismatch
			return denial
		}

		var serial, certificatePEM, issuer string
		var chainPEM []string
		generation := customerGeneration
		if csr != nil {
			publicKey, ok := csr.PublicKey.(*ecdsa.PublicKey)
			if !ok || publicKey.Curve != elliptic.P256() {
				denial.reason = ReasonInvalidCSR
				return denial
			}
			leaf, err := signAgentCertificate(s.identity, s.now(), agentID, publicKey)
			if err != nil {
				return err
			}
			if err := insertCertificate(ctx, tx, s.engine, record.hostID, agentID, leaf.Certificate, leaf.Issuer.Generation); err != nil {
				return err
			}
			serial = leaf.Serial
			certificatePEM = string(encodeCertificatePEM(leaf.Certificate))
			issuer = "platform"
			chainPEM = s.chainPEM()
			generation = leaf.Issuer.Generation
		} else {
			if err := insertCertificate(ctx, tx, s.engine, record.hostID, agentID, presented, customerGeneration); err != nil {
				return err
			}
			serial = presented.SerialNumber.String()
			certificatePEM = string(encodeCertificatePEM(presented))
			issuer = "customer"
			chainPEM = []string{presentedIssuer}
		}
		if err := markHostEnrolled(ctx, tx, s.engine, record.hostID, agentID); err != nil {
			return err
		}
		if err := audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           agentActor,
			Effective:       agentID,
			Scope:           record.cluster,
			Action:          actionEnroll,
			ObjectType:      objectHost,
			ObjectID:        record.hostID,
			NewState:        stateEnrolled,
			ControllerEpoch: s.epochValue(),
			Detail: map[string]any{
				"agent_id":    agentID,
				"hostname":    hostname,
				"serial":      serial,
				"generation":  generation,
				"issuer":      issuer,
				"role":        "client",
				"fingerprint": fingerprint,
			},
		}); err != nil {
			return err
		}

		response = &agentv1.EnrollResponse{
			Accepted:       true,
			Epoch:          s.epochValue(),
			AgentId:        agentID,
			CertificatePem: certificatePEM,
			ChainPem:       chainPEM,
		}
		return nil
	})
	if err != nil {
		var refusal enrollDenial
		if asDenial(err, &refusal) {
			s.recordEnrollDenial(ctx, refusal)
			return refusedEnroll(s.epochValue(), refusal.reason), nil
		}
		return nil, fmt.Errorf("agentchannel: cannot enroll the host: %w", err)
	}
	return response, nil
}

func asDenial(err error, target *enrollDenial) bool {
	var denial enrollDenial
	if !errors.As(err, &denial) {
		return false
	}
	*target = denial
	return true
}

func (s *Server) recordEnrollDenial(ctx context.Context, denial enrollDenial) {
	scope := denial.cluster
	if scope == "" {
		scope = unknownScope
	}
	object := denial.hostID
	if object == "" {
		object = unknownObject
	}
	_ = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           agentActor,
			Effective:       agentActor,
			Scope:           scope,
			Action:          actionEnroll,
			ObjectType:      objectHost,
			ObjectID:        object,
			NewState:        stateDenied,
			ControllerEpoch: s.epochValue(),
			Detail:          map[string]any{"reason": denial.reason},
		})
	})
}

type tokenRecord struct {
	hostID      string
	cluster     string
	dnsName     string
	fingerprint string
	used        bool
	expired     bool
}

func readToken(ctx context.Context, tx *sql.Tx, engine store.Engine, token string) (tokenRecord, bool, error) {
	query := store.Bind(engine, `SELECT t.host_id, h.cluster_name, h.dns_name, h.ssh_host_key_fingerprint,
       CASE WHEN t.used_at IS NULL THEN 0 ELSE 1 END,
       CASE WHEN t.expires_at <= CURRENT_TIMESTAMP(6) THEN 1 ELSE 0 END
FROM enrollment_token t JOIN host h ON h.host_id = t.host_id
WHERE t.token_hash = ?`)
	var record tokenRecord
	var used, expired int
	err := tx.QueryRowContext(ctx, query, tokenHash(token)).Scan(&record.hostID, &record.cluster, &record.dnsName, &record.fingerprint, &used, &expired)
	switch {
	case err == sql.ErrNoRows:
		return tokenRecord{}, false, nil
	case err != nil:
		return tokenRecord{}, false, fmt.Errorf("agentchannel: cannot read the enrollment token: %w", err)
	}
	record.used = used == 1
	record.expired = expired == 1
	return record, true, nil
}

func consumeToken(ctx context.Context, tx *sql.Tx, engine store.Engine, token string) (int64, error) {
	query := store.Bind(engine, "UPDATE enrollment_token SET used_at = CURRENT_TIMESTAMP(6) WHERE token_hash = ? AND used_at IS NULL AND expires_at > CURRENT_TIMESTAMP(6)")
	result, err := tx.ExecContext(ctx, query, tokenHash(token))
	if err != nil {
		return 0, fmt.Errorf("agentchannel: cannot consume the enrollment token: %w", err)
	}
	return result.RowsAffected()
}

func insertCertificate(ctx context.Context, tx *sql.Tx, engine store.Engine, hostID, agentID string, certificate *x509.Certificate, generation int) error {
	query := store.Bind(engine, "INSERT INTO agent_certificate (serial, host_id, agent_id, role, generation, not_before, not_after) VALUES (?, ?, ?, 'client', ?, ?, ?)")
	if _, err := tx.ExecContext(ctx, query, certificate.SerialNumber.String(), hostID, agentID, generation, certificate.NotBefore.UTC(), certificate.NotAfter.UTC()); err != nil {
		return fmt.Errorf("agentchannel: cannot record the agent certificate: %w", err)
	}
	return nil
}

func (s *Server) admittedCertificate(source string) (*x509.Certificate, string, error) {
	if trimmed(source) == "" {
		return nil, "", fmt.Errorf("%w: neither a certificate request nor a certificate was presented", ErrInvalidCSR)
	}
	certificate, err := keystore.ParseCertificatePEM([]byte(source))
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrAdmittedCertificate, err)
	}
	if certificate.IsCA || !hasClientAuth(certificate) {
		return nil, "", fmt.Errorf("%w: the certificate is not a client certificate", ErrAdmittedCertificate)
	}
	now := s.now()
	if now.Before(certificate.NotBefore) || now.After(certificate.NotAfter) {
		return nil, "", fmt.Errorf("%w: the certificate is outside its validity period", ErrAdmittedCertificate)
	}
	chains, err := certificate.Verify(x509.VerifyOptions{
		Roots:       s.anchors,
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrAdmittedCertificate, err)
	}
	anchor := chains[0][len(chains[0])-1]
	return certificate, string(encodeCertificatePEM(anchor)), nil
}

func markHostEnrolled(ctx context.Context, tx *sql.Tx, engine store.Engine, hostID, agentID string) error {
	query := store.Bind(engine, "UPDATE host SET state = 'enrolled', agent_id = ?, enrolled_at = CURRENT_TIMESTAMP(6), last_seen_at = NULL WHERE host_id = ?")
	result, err := tx.ExecContext(ctx, query, agentID, hostID)
	if err != nil {
		return fmt.Errorf("agentchannel: cannot mark the host enrolled: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("agentchannel: cannot read the host update: %w", err)
	}
	if affected != 1 {
		return fmt.Errorf("agentchannel: the inventory host disappeared during enrollment")
	}
	return nil
}

func parseRequest(source string) (*x509.CertificateRequest, error) {
	request, err := keystore.ParseRequestPEM([]byte(source))
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidCSR, err)
	}
	if err := request.CheckSignature(); err != nil {
		return nil, fmt.Errorf("%w: the signature is invalid", ErrInvalidCSR)
	}
	return request, nil
}

func tokenHash(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func randomAgentID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("agentchannel: cannot draw an agent identity: %w", err)
	}
	return "agent-" + hex.EncodeToString(buffer), nil
}

func (s *Server) chainPEM() []string {
	return s.identity.ChainPEM()
}

func (s *Server) epochValue() int64 {
	if s.epoch == nil {
		return 0
	}
	return s.epoch.Value()
}

func refusedEnroll(epoch int64, reason string) *agentv1.EnrollResponse {
	return &agentv1.EnrollResponse{Accepted: false, Epoch: epoch, Reason: reason}
}

func trimmed(value string) string {
	return strings.TrimSpace(value)
}
