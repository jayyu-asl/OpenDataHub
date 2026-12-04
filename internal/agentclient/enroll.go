package agentclient

import (
	"context"
	"fmt"
	"os"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentconfig"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
)

const enrollTimeout = 30 * time.Second

type Credential struct {
	KeyPEM         []byte
	CertificatePEM []byte
}

func Enroll(ctx context.Context, cfg agentconfig.Config, token string) (State, error) {
	return enroll(ctx, cfg, token, nil)
}

func EnrollWithCredential(ctx context.Context, cfg agentconfig.Config, token string, credential Credential) (State, error) {
	return enroll(ctx, cfg, token, &credential)
}

func enroll(ctx context.Context, cfg agentconfig.Config, token string, credential *Credential) (State, error) {
	hostname, err := hostnameOf(cfg)
	if err != nil {
		return State{}, err
	}
	fingerprint, err := SSHHostKeyFingerprint(cfg.SSHHostKey)
	if err != nil {
		return State{}, err
	}

	request := &agentv1.EnrollRequest{
		Token:                 token,
		Hostname:              hostname,
		SshHostKeyFingerprint: fingerprint,
	}
	var keyPEM []byte
	if credential == nil {
		generatedKey, requestPEM, err := GenerateKeyAndRequest(hostname)
		if err != nil {
			return State{}, err
		}
		keyPEM = generatedKey
		request.CsrPem = string(requestPEM)
	} else {
		keyPEM = credential.KeyPEM
		request.CertificatePem = string(credential.CertificatePEM)
		if _, err := keystore.ParsePrivateKeyPEM(keyPEM); err != nil {
			return State{}, fmt.Errorf("agent: the presented private key is not an ECDSA P-256 key")
		}
	}

	rootPEM, err := os.ReadFile(cfg.CAPath)
	if err != nil {
		return State{}, fmt.Errorf("agent: cannot read the trust anchor at %s", cfg.CAPath)
	}
	tlsConfig, err := clientTLSConfig(rootPEM, nil, cfg.ServerName())
	if err != nil {
		return State{}, err
	}
	connection, err := dial(cfg.Manager.Address, tlsConfig)
	if err != nil {
		return State{}, err
	}
	defer func() { _ = connection.Close() }()

	callCtx, cancel := context.WithTimeout(ctx, enrollTimeout)
	defer cancel()
	response, err := agentv1.NewAgentChannelClient(connection).Enroll(callCtx, request)
	if err != nil {
		return State{}, fmt.Errorf("agent: cannot reach the Manager: %w", err)
	}
	if !response.GetAccepted() {
		return State{}, Refusal{Reason: response.GetReason()}
	}
	certificate, err := keystore.ParseCertificatePEM([]byte(response.GetCertificatePem()))
	if err != nil {
		return State{}, fmt.Errorf("agent: the Manager returned no usable certificate")
	}

	state := State{
		AgentID:           response.GetAgentId(),
		Hostname:          hostname,
		ManagerAddress:    cfg.Manager.Address,
		ControllerEpoch:   response.GetEpoch(),
		CertificateSerial: certificate.SerialNumber.String(),
		EnrolledAt:        time.Now().UTC(),
	}
	if err := StoreIdentity(cfg.StateDir, state, keyPEM, []byte(response.GetCertificatePem()), response.GetChainPem()); err != nil {
		return State{}, err
	}
	return state, nil
}

func hostnameOf(cfg agentconfig.Config) (string, error) {
	if cfg.Hostname != "" {
		return cfg.Hostname, nil
	}
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "", fmt.Errorf("agent: no hostname is configured and the host reports none")
	}
	return name, nil
}
