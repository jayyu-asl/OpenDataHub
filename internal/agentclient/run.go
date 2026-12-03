package agentclient

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentconfig"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

const (
	rpcTimeout            = 10 * time.Second
	initialBackoff        = 100 * time.Millisecond
	maximumBackoff        = 5 * time.Second
	reasonControllerStale = "controller_stale"
)

type Refusal struct {
	Reason string
}

func (r Refusal) Error() string {
	return "agent: the Manager refused the connection: " + r.Reason
}

func Run(ctx context.Context, cfg agentconfig.Config, out io.Writer) error {
	state, err := LoadState(cfg.StateDir)
	if err != nil {
		return err
	}
	certificate, err := LoadCertificate(cfg.StateDir)
	if err != nil {
		return err
	}
	rootPEM, err := os.ReadFile(cfg.CAPath)
	if err != nil {
		return fmt.Errorf("agent: cannot read the trust anchor at %s", cfg.CAPath)
	}
	tlsConfig, err := clientTLSConfig(rootPEM, &certificate, cfg.ServerName())
	if err != nil {
		return err
	}

	backoff := initialBackoff
	for {
		if ctx.Err() != nil {
			return nil
		}
		connected, err := session(ctx, cfg, &state, tlsConfig, out)
		if connected {
			backoff = initialBackoff
		}
		if err == nil {
			return nil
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

func session(ctx context.Context, cfg agentconfig.Config, state *State, tlsConfig *tls.Config, out io.Writer) (bool, error) {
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

	ticker := time.NewTicker(cfg.HeartbeatInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return true, nil
		case <-ticker.C:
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
		}
	}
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
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled, codes.Aborted, codes.Internal, codes.Unknown:
		return true
	}
	return false
}
