package agentclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentconfig"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/pki"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

const (
	rpcTimeout            = 10 * time.Second
	initialBackoff        = 100 * time.Millisecond
	maximumBackoff        = 5 * time.Second
	maximumRenewalBackoff = 5 * time.Minute
	reasonControllerStale = "controller_stale"
)

var errRenewed = errors.New("agent: the certificate was renewed")

type Refusal struct {
	Reason string
}

func (r Refusal) Error() string {
	return "agent: the Manager refused the connection: " + r.Reason
}

func Run(ctx context.Context, cfg agentconfig.Config, out io.Writer) error {
	backoff := initialBackoff
	for {
		if ctx.Err() != nil {
			return nil
		}
		connected, err := attempt(ctx, cfg, out)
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
		if returned, ok := status.FromError(err); ok && returned.Code() == codes.PermissionDenied {
			return Refusal{Reason: returned.Message()}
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

func attempt(ctx context.Context, cfg agentconfig.Config, out io.Writer) (bool, error) {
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
	return session(ctx, cfg, &state, certificate.Leaf, tlsConfig, out)
}

func session(ctx context.Context, cfg agentconfig.Config, state *State, leaf *x509.Certificate, tlsConfig *tls.Config, out io.Writer) (bool, error) {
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

	nextRenewal := pki.RenewalDueAt(leaf.NotBefore, leaf.NotAfter)
	renewalBackoff := initialBackoff
	ticker := time.NewTicker(cfg.HeartbeatInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return true, nil
		case now := <-ticker.C:
			beatCtx, cancel := context.WithTimeout(ctx, rpcTimeout)
			beat, err := client.Heartbeat(beatCtx, &agentv1.HeartbeatRequest{
				AgentId:      state.AgentID,
				AgentVersion: version.Current().Version,
				EpochSeen:    state.ControllerEpoch,
			})
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return true, nil
				}
				return true, err
			}
			if !beat.GetAccepted() {
				return true, Refusal{Reason: beat.GetReason()}
			}
			if beat.GetEpoch() < state.ControllerEpoch {
				return true, Refusal{Reason: reasonControllerStale}
			}
			if beat.GetEpoch() != state.ControllerEpoch {
				if err := advanceEpoch(cfg.StateDir, state, beat.GetEpoch()); err != nil {
					return true, err
				}
			}

			now = now.UTC()
			if pki.State(now, leaf.NotBefore, leaf.NotAfter) == pki.StateWarning {
				fmt.Fprintf(out, "agent: the certificate expires at %s, within %v\n",
					leaf.NotAfter.UTC().Format(time.RFC3339), pki.WarningWindow)
			}
			if now.Before(nextRenewal) {
				continue
			}

			renewErr := renew(ctx, cfg, client, state, out)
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
		}
	}
}

func renew(ctx context.Context, cfg agentconfig.Config, client agentv1.AgentChannelClient, state *State, out io.Writer) error {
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
