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
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const enrollMethod = "/odh.agent.v1.AgentChannel/Enroll"

const (
	ReasonUnknownToken        = "unknown_token"
	ReasonTokenUsed           = "token_used"
	ReasonTokenExpired        = "token_expired"
	ReasonHostnameMismatch    = "hostname_mismatch"
	ReasonFingerprintMismatch = "ssh_fingerprint_mismatch"
	ReasonCertificateUnknown  = "certificate_unknown"
	ReasonAgentMismatch       = "agent_mismatch"
	ReasonEpochNotHeld        = "epoch_not_held"
	ReasonEpochStale          = "epoch_stale"
	ReasonEpochUnknown        = "epoch_unknown"
	ReasonVersionMismatch     = "version_mismatch"
	ReasonInvalidCSR          = "csr_invalid"
)

var (
	ErrInvalidCSR = errors.New("agentchannel: the certificate request is not usable")
	ErrNoDatabase = errors.New("agentchannel: the management database is not open")
	ErrNoEpoch    = errors.New("agentchannel: the controller epoch authority is not available")
	ErrNoAttempts = errors.New("agentchannel: the attempt manager is not available")
)

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

type Options struct {
	DB       *store.DB
	Identity keystore.Identity
	Epoch    EpochAuthority
	Attempts *attempt.Manager
	Version  string
	Now      func() time.Time
}

type Server struct {
	agentv1.UnimplementedAgentChannelServer

	db       *store.DB
	engine   store.Engine
	identity keystore.Identity
	epoch    EpochAuthority
	attempts *attempt.Manager
	version  string
	now      func() time.Time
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
	return &Server{
		db:       opts.DB,
		engine:   opts.DB.Engine(),
		identity: opts.Identity,
		epoch:    opts.Epoch,
		attempts: opts.Attempts,
		version:  opts.Version,
		now:      now,
	}, nil
}

func ServerTLSConfig(identity keystore.Identity, now time.Time) (*tls.Config, error) {
	leaf, err := signServerLeaf(identity, now)
	if err != nil {
		return nil, err
	}
	intermediate, err := identity.Certificate()
	if err != nil {
		return nil, err
	}
	root, err := identity.Root()
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	return &tls.Config{
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{leaf.Certificate.Raw, intermediate.Raw},
			PrivateKey:  leaf.PrivateKey,
			Leaf:        leaf.Certificate,
		}},
		ClientAuth: tls.VerifyClientCertIfGiven,
		ClientCAs:  roots,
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

func (s *Server) requireAgentCertificate(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if info.FullMethod == enrollMethod {
		return handler(ctx, req)
	}
	certificate := peerCertificate(ctx)
	if certificate == nil {
		return nil, status.Error(codes.Unauthenticated, "client_certificate_required")
	}
	return handler(context.WithValue(ctx, certificateKey{}, certificate), req)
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
