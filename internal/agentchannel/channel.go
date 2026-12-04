package agentchannel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	enrollMethod    = "/odh.agent.v1.AgentChannel/Enroll"
	helloMethod     = "/odh.agent.v1.AgentChannel/Hello"
	heartbeatMethod = "/odh.agent.v1.AgentChannel/Heartbeat"
	renewMethod     = "/odh.agent.v1.AgentChannel/Renew"

	ReasonUnknownToken        = "unknown_token"
	ReasonTokenUsed           = "token_used"
	ReasonTokenExpired        = "token_expired"
	ReasonHostnameMismatch    = "hostname_mismatch"
	ReasonFingerprintMismatch = "ssh_fingerprint_mismatch"
	ReasonCertificateUnknown  = "certificate_unknown"
	ReasonCertificateInvalid  = "certificate_invalid"
	ReasonCertificateExpired  = "certificate_expired"
	ReasonAgentMismatch       = "agent_mismatch"
	ReasonRevoked             = "revoked"
	ReasonEpochNotHeld        = "epoch_not_held"
	ReasonEpochStale          = "epoch_stale"
	ReasonEpochUnknown        = "epoch_unknown"
	ReasonVersionMismatch     = "version_mismatch"
	ReasonInvalidCSR          = "csr_invalid"

	reasonCertificateRequired = "client_certificate_required"
	reasonInternal            = "internal"
)

var (
	ErrInvalidCSR = errors.New("agentchannel: the certificate request is not usable")
	ErrNoDatabase = errors.New("agentchannel: the management database is not open")
	ErrNoEpoch    = errors.New("agentchannel: the controller epoch authority is not available")
	ErrNoAttempts = errors.New("agentchannel: the attempt manager is not available")
)

var methodActions = map[string]string{
	helloMethod:     actionHello,
	heartbeatMethod: actionHeartbeat,
	renewMethod:     actionRenew,
}

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

type Options struct {
	DB       *store.DB
	Identity keystore.Identity
	Epoch    EpochAuthority
	Attempts *attempt.Manager
	Compat   *compat.Service
	Version  string
	Now      func() time.Time
}

type Server struct {
	agentv1.UnimplementedAgentChannelServer

	db         *store.DB
	engine     store.Engine
	identity   keystore.Identity
	epoch      EpochAuthority
	attempts   *attempt.Manager
	compat     *compat.Service
	version    string
	now        func() time.Time
	generation int
	anchors    *x509.CertPool
}

func New(opts Options) (*Server, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.Epoch == nil {
		return nil, ErrNoEpoch
	}
	if opts.Attempts == nil {
		return nil, ErrNoAttempts
	}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	generation, err := opts.Identity.ActiveGeneration()
	if err != nil {
		return nil, err
	}
	anchors, err := opts.Identity.TrustPool(now())
	if err != nil {
		return nil, err
	}
	return &Server{
		db:         opts.DB,
		engine:     opts.DB.Engine(),
		identity:   opts.Identity,
		epoch:      opts.Epoch,
		attempts:   opts.Attempts,
		compat:     opts.Compat,
		version:    opts.Version,
		now:        now,
		generation: generation.Generation,
		anchors:    anchors,
	}, nil
}

func ServerTLSConfig(identity keystore.Identity, now time.Time) (*tls.Config, error) {
	leaf, err := signServerLeaf(identity, now)
	if err != nil {
		return nil, err
	}
	issuer, err := leaf.Issuer.Certificate()
	if err != nil {
		return nil, err
	}
	anchors, err := identity.TrustPool(now)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{leaf.Certificate.Raw, issuer.Raw},
			PrivateKey:  leaf.PrivateKey,
			Leaf:        leaf.Certificate,
		}},
		ClientAuth: tls.VerifyClientCertIfGiven,
		ClientCAs:  anchors,
		MinVersion: tls.VersionTLS12,
	}, nil
}

func (s *Server) GRPCServer(tlsConfig *tls.Config) *grpc.Server {
	server := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(tlsConfig)),
		grpc.ChainUnaryInterceptor(s.requireAgentCertificate),
	)
	agentv1.RegisterAgentChannelServer(server, s)
	return server
}

type certificateKey struct{}

type agentRecordKey struct{}

func (s *Server) requireAgentCertificate(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if info.FullMethod == enrollMethod {
		return handler(ctx, req)
	}
	certificate := peerCertificate(ctx)
	if certificate == nil {
		return nil, status.Error(codes.Unauthenticated, reasonCertificateRequired)
	}

	record, found, err := readAgent(ctx, s.db, s.engine, certificate.SerialNumber.String())
	if err != nil {
		return nil, status.Error(codes.Internal, reasonInternal)
	}
	if found && record.revoked() {
		s.recordRefusal(ctx, handshake{action: actionOf(info.FullMethod), agentID: record.agentID}, record, ReasonRevoked)
		return nil, status.Error(codes.PermissionDenied, ReasonRevoked)
	}

	ctx = context.WithValue(ctx, certificateKey{}, certificate)
	if found {
		ctx = context.WithValue(ctx, agentRecordKey{}, record)
	}
	return handler(ctx, req)
}

func actionOf(method string) string {
	if action, ok := methodActions[method]; ok {
		return action
	}
	return method
}

func peerCertificate(ctx context.Context) *x509.Certificate {
	remote, ok := peer.FromContext(ctx)
	if !ok {
		return nil
	}
	info, ok := remote.AuthInfo.(credentials.TLSInfo)
	if !ok {
		return nil
	}
	chains := info.State.VerifiedChains
	if len(chains) == 0 || len(chains[0]) == 0 {
		return nil
	}
	return chains[0][0]
}

func certificateFrom(ctx context.Context) *x509.Certificate {
	certificate, _ := ctx.Value(certificateKey{}).(*x509.Certificate)
	return certificate
}

func agentRecordFrom(ctx context.Context) (agentRecord, bool) {
	record, ok := ctx.Value(agentRecordKey{}).(agentRecord)
	return record, ok
}
