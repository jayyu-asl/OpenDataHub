package agentclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentconfig"
	"github.com/jayyu-asl/OpenDataHub/internal/agentstore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/pki"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

const (
	rpcTimeout            = 10 * time.Second
	initialBackoff        = 100 * time.Millisecond
	maximumBackoff        = 5 * time.Second
	maximumRenewalBackoff = 5 * time.Minute
	reasonControllerStale = "controller_stale"
	minimumRenewal        = 500 * time.Millisecond
	deliveryAttempts      = 6
)

var errRenewed = errors.New("agent: the certificate was renewed")

var permanentResultReasons = []string{
	"authority_lost",
	"unknown_attempt",
	"invalid_result",
	"agent_unknown",
	"certificate_unknown",
	"agent_mismatch",
	"epoch_stale",
	"epoch_unknown",
	"evidence_evicted",
}

type Refusal struct {
	Reason string
}

func (r Refusal) Error() string {
	return "agent: the Manager refused the connection: " + r.Reason
}

type StartRefusal struct {
	Reason string
}

func (r StartRefusal) Error() string {
	return "agent: refusing to start: " + r.Reason
}

func Run(ctx context.Context, cfg agentconfig.Config, out io.Writer) error {
	if err := cfg.VerifyPlacedDocuments(); err != nil {
		return StartRefusal{Reason: err.Error()}
	}
	manifest, err := rolemanifest.Load(cfg.RoleManifest, cfg.RoleManifestSchema)
	if err != nil {
		return StartRefusal{Reason: "role_manifest: " + err.Error()}
	}
	executor := Executor{Admission: privilege.Admit(manifest), PatroniAddress: os.Getenv(PatroniAddressEnv)}

	store, err := agentstore.Open(agentstore.Options{StateDir: cfg.StateDir, BufferEntries: cfg.BufferSize()})
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	backoff := initialBackoff
	for {
		if ctx.Err() != nil {
			return nil
		}
		connected, err := attempt(ctx, cfg, out, store, executor)
		if connected {
			backoff = initialBackoff
		}
		if err == nil {
			return nil
		}
		if errors.Is(err, errRenewed) {
			continue
		}
		var refusal Refusal
		if errors.As(err, &refusal) {
			return err
		}
		if !transient(err) {
			return err
		}
		fmt.Fprintf(out, "agent: reconnecting after %v\n", err)
		if !wait(ctx, backoff) {
			return nil
		}
		backoff *= 2
		if backoff > maximumBackoff {
			backoff = maximumBackoff
		}
	}
}

func attempt(ctx context.Context, cfg agentconfig.Config, out io.Writer, store *agentstore.Store, executor Executor) (bool, error) {
	state, err := LoadState(cfg.StateDir)
	if err != nil {
		return false, err
	}
	certificate, err := LoadCertificate(cfg.StateDir)
	if err != nil {
		return false, err
	}
	rootPEM, err := os.ReadFile(cfg.CAPath)
	if err != nil {
		return false, fmt.Errorf("agent: cannot read the trust anchor at %s", cfg.CAPath)
	}
	tlsConfig, err := clientTLSConfig(rootPEM, &certificate, cfg.ServerName())
	if err != nil {
		return false, err
	}
	return session(ctx, cfg, &state, certificate.Leaf, tlsConfig, store, executor, out)
}

func session(ctx context.Context, cfg agentconfig.Config, state *State, leaf *x509.Certificate, tlsConfig *tls.Config, store *agentstore.Store, executor Executor, out io.Writer) (bool, error) {
	connection, err := dial(cfg.Manager.Address, tlsConfig)
	if err != nil {
		return false, err
	}
	defer func() { _ = connection.Close() }()
	client := agentv1.NewAgentChannelClient(connection)

	helloCtx, cancel := context.WithTimeout(ctx, rpcTimeout)
	hello, err := client.Hello(helloCtx, &agentv1.HelloRequest{
		AgentId:      state.AgentID,
		AgentVersion: version.Current().Version,
		EpochSeen:    state.ControllerEpoch,
	})
	cancel()
	if err != nil {
		return false, err
	}
	if !hello.GetAccepted() {
		return true, Refusal{Reason: hello.GetReason()}
	}
	if hello.GetEpoch() < state.ControllerEpoch {
		return true, Refusal{Reason: reasonControllerStale}
	}
	if hello.GetEpoch() != state.ControllerEpoch {
		if err := advanceEpoch(cfg.StateDir, state, hello.GetEpoch()); err != nil {
			return true, err
		}
	}
	fmt.Fprintf(out, "agent: connected to %s at epoch %d\n", cfg.Manager.Address, hello.GetEpoch())

	if err := redeliverPending(ctx, client, store, state.AgentID, out); err != nil {
		return true, err
	}

	nextRenewal := pki.RenewalDueAt(leaf.NotBefore, leaf.NotAfter)
	renewalBackoff := initialBackoff

	heartbeat := time.NewTicker(cfg.HeartbeatInterval())
	defer heartbeat.Stop()
	poll := time.NewTicker(cfg.ClaimInterval())
	defer poll.Stop()

	var busy atomic.Bool
	delivered := make(chan error, 1)
	for {
		select {
		case <-ctx.Done():
			return true, nil
		case <-heartbeat.C:
			if err := beat(ctx, client, state, cfg, out); err != nil {
				return true, err
			}
			now := time.Now().UTC()
			if pki.State(now, leaf.NotBefore, leaf.NotAfter) == pki.StateWarning {
				fmt.Fprintf(out, "agent: the certificate expires at %s, within %v\n", leaf.NotAfter.UTC().Format(time.RFC3339), pki.WarningWindow)
			}
			if now.Before(nextRenewal) {
				continue
			}
			renewErr := renewCertificate(ctx, cfg, client, state, out)
			if renewErr == nil {
				return true, errRenewed
			}
			var refusal Refusal
			if errors.As(renewErr, &refusal) {
				return true, renewErr
			}
			fmt.Fprintf(out, "agent: the certificate was not renewed: %v\n", renewErr)
			nextRenewal = now.Add(renewalBackoff)
			renewalBackoff *= 2
			if renewalBackoff > maximumRenewalBackoff {
				renewalBackoff = maximumRenewalBackoff
			}
		case err := <-delivered:
			busy.Store(false)
			if err != nil {
				return true, err
			}
		case <-poll.C:
			if busy.Load() {
				continue
			}
			claimed, err := claim(ctx, client, state)
			if err != nil {
				if ctx.Err() != nil {
					return true, nil
				}
				return true, err
			}
			if !claimed.GetHasWork() {
				continue
			}
			busy.Store(true)
			agentID := state.AgentID
			go func(work *agentv1.ClaimResponse) {
				delivered <- deliverClaim(ctx, client, agentID, store, executor, work, out)
			}(claimed)
		}
	}
}

func beat(ctx context.Context, client agentv1.AgentChannelClient, state *State, cfg agentconfig.Config, out io.Writer) error {
	beatCtx, cancel := context.WithTimeout(ctx, rpcTimeout)
	response, err := client.Heartbeat(beatCtx, &agentv1.HeartbeatRequest{
		AgentId:      state.AgentID,
		AgentVersion: version.Current().Version,
		EpochSeen:    state.ControllerEpoch,
	})
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	if !response.GetAccepted() {
		return Refusal{Reason: response.GetReason()}
	}
	if response.GetEpoch() < state.ControllerEpoch {
		return Refusal{Reason: reasonControllerStale}
	}
	if response.GetEpoch() != state.ControllerEpoch {
		return advanceEpoch(cfg.StateDir, state, response.GetEpoch())
	}
	return nil
}

func claim(ctx context.Context, client agentv1.AgentChannelClient, state *State) (*agentv1.ClaimResponse, error) {
	claimCtx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	response, err := client.Claim(claimCtx, &agentv1.ClaimRequest{
		AgentId:      state.AgentID,
		AgentVersion: version.Current().Version,
		EpochSeen:    state.ControllerEpoch,
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

func renewLease(ctx context.Context, client agentv1.AgentChannelClient, agentID, attemptID string, fence int64, expires time.Time, lost *atomic.Bool, cancelRequested *atomic.Bool, stopEffect context.CancelFunc, out io.Writer) {
	interval := renewalInterval(expires)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			callCtx, cancel := context.WithTimeout(ctx, rpcTimeout)
			response, err := client.RenewLease(callCtx, &agentv1.RenewLeaseRequest{AgentId: agentID, AttemptId: attemptID, Fence: fence})
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				lost.Store(true)
				fmt.Fprintf(out, "agent: cannot renew the lease on attempt %s: %v\n", attemptID, err)
				return
			}
			if !response.GetAccepted() {
				lost.Store(true)
				fmt.Fprintf(out, "agent: the lease on attempt %s at fence %d is gone: %s\n", attemptID, fence, response.GetReason())
				return
			}
			if response.GetCancelRequested() {
				cancelRequested.Store(true)
				stopEffect()
				return
			}
		}
	}
}

func renewalInterval(expires time.Time) time.Duration {
	if expires.IsZero() || !expires.After(time.Now()) {
		return rpcTimeout
	}
	remaining := time.Until(expires) / 3
	if remaining < minimumRenewal {
		return minimumRenewal
	}
	return remaining
}

func permanent(reason string) bool {
	for _, candidate := range permanentResultReasons {
		if candidate == reason {
			return true
		}
	}
	return false
}

func renewCertificate(ctx context.Context, cfg agentconfig.Config, client agentv1.AgentChannelClient, state *State, out io.Writer) error {
	hostname, err := hostnameOf(cfg)
	if err != nil {
		return err
	}
	keyPEM, requestPEM, err := GenerateKeyAndRequest(hostname)
	if err != nil {
		return err
	}

	callCtx, cancel := context.WithTimeout(ctx, rpcTimeout)
	response, err := client.Renew(callCtx, &agentv1.RenewRequest{
		AgentId: state.AgentID,
		CsrPem:  string(requestPEM),
	})
	cancel()
	if err != nil {
		return err
	}
	if !response.GetAccepted() {
		return Refusal{Reason: response.GetReason()}
	}
	certificate, err := keystore.ParseCertificatePEM([]byte(response.GetCertificatePem()))
	if err != nil {
		return fmt.Errorf("agent: the Manager returned no usable certificate")
	}

	next := *state
	next.CertificateSerial = certificate.SerialNumber.String()
	if err := StoreIdentity(cfg.StateDir, next, keyPEM, []byte(response.GetCertificatePem()), response.GetChainPem()); err != nil {
		return err
	}
	*state = next
	fmt.Fprintf(out, "agent: renewed the certificate as %s, valid until %s\n",
		next.CertificateSerial, certificate.NotAfter.UTC().Format(time.RFC3339))
	return nil
}

func advanceEpoch(stateDir string, state *State, epoch int64) error {
	state.ControllerEpoch = epoch
	return SaveState(stateDir, *state)
}

func wait(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func transient(err error) bool {
	returned, ok := status.FromError(err)
	if !ok {
		return false
	}
	switch returned.Code() {
	case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled, codes.Aborted, codes.Internal, codes.Unknown:
		return true
	}
	return false
}
