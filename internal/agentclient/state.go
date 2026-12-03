package agentclient

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
)

const (
	stateFile       = "agent.json"
	keyFile         = "agent.key"
	certificateFile = "agent.crt"
	chainFile       = "chain.pem"
)

type State struct {
	AgentID           string    `json:"agent_id"`
	Hostname          string    `json:"hostname"`
	ManagerAddress    string    `json:"manager_address"`
	ControllerEpoch   int64     `json:"controller_epoch"`
	CertificateSerial string    `json:"certificate_serial"`
	EnrolledAt        time.Time `json:"enrolled_at"`
}

func StatePath(stateDir string) string {
	return filepath.Join(stateDir, stateFile)
}

func LoadState(stateDir string) (State, error) {
	source, err := os.ReadFile(StatePath(stateDir))
	if err != nil {
		return State{}, fmt.Errorf("agent: no enrolled identity in %s", stateDir)
	}
	var state State
	if err := json.Unmarshal(source, &state); err != nil {
		return State{}, fmt.Errorf("agent: the stored identity is not readable")
	}
	if state.AgentID == "" {
		return State{}, fmt.Errorf("agent: the stored identity names no agent")
	}
	return state, nil
}

func SaveState(stateDir string, state State) error {
	source, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("agent: cannot encode the agent state: %w", err)
	}
	return writeAtomic(StatePath(stateDir), source, 0o600)
}

func LoadCertificate(stateDir string) (tls.Certificate, error) {
	keySource, err := os.ReadFile(filepath.Join(stateDir, keyFile))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("agent: no private key in %s", stateDir)
	}
	key, err := keystore.ParsePrivateKeyPEM(keySource)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("agent: the stored private key is not readable")
	}
	certificateSource, err := os.ReadFile(filepath.Join(stateDir, certificateFile))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("agent: no certificate in %s", stateDir)
	}
	leaf, err := keystore.ParseCertificatePEM(certificateSource)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("agent: the stored certificate is not readable")
	}

	chain := [][]byte{leaf.Raw}
	chainSource, err := os.ReadFile(filepath.Join(stateDir, chainFile))
	if err == nil {
		parsed, err := parseChain(chainSource)
		if err != nil {
			return tls.Certificate{}, err
		}
		chain = append(chain, parsed...)
	}
	return tls.Certificate{Certificate: chain, PrivateKey: key, Leaf: leaf}, nil
}

func StoreIdentity(stateDir string, state State, keyPEM, certificatePEM []byte, chainPEM []string) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return fmt.Errorf("agent: cannot create the state directory: %w", err)
	}
	if err := writeAtomic(filepath.Join(stateDir, keyFile), keyPEM, 0o600); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(stateDir, certificateFile), certificatePEM, 0o644); err != nil {
		return err
	}
	var chain []byte
	for _, entry := range chainPEM {
		chain = append(chain, []byte(entry)...)
	}
	if err := writeAtomic(filepath.Join(stateDir, chainFile), chain, 0o644); err != nil {
		return err
	}
	return SaveState(stateDir, state)
}

func parseChain(source []byte) ([][]byte, error) {
	var parsed [][]byte
	rest := source
	for {
		block, remaining := pem.Decode(rest)
		if block == nil {
			break
		}
		rest = remaining
		if block.Type != "CERTIFICATE" {
			continue
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("agent: the stored chain is not readable")
		}
		parsed = append(parsed, certificate.Raw)
	}
	if len(parsed) == 0 {
		return nil, fmt.Errorf("agent: the stored chain carries no certificate")
	}
	return parsed, nil
}

func writeAtomic(path string, content []byte, mode os.FileMode) error {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".odh-agent-")
	if err != nil {
		return fmt.Errorf("agent: cannot write %s", path)
	}
	name := temporary.Name()
	defer func() { _ = os.Remove(name) }()

	if err := temporary.Chmod(mode); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("agent: cannot write %s", path)
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("agent: cannot write %s", path)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("agent: cannot write %s", path)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("agent: cannot write %s", path)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("agent: cannot write %s", path)
	}
	return nil
}
