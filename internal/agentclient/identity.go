package agentclient

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"os"
	"strings"

	"golang.org/x/crypto/ssh"
)

func GenerateKeyAndRequest(commonName string) ([]byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("agent: cannot generate the host key: %w", err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: commonName},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}, key)
	if err != nil {
		return nil, nil, fmt.Errorf("agent: cannot build the certificate request: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("agent: cannot encode the host key: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	requestPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	return keyPEM, requestPEM, nil
}

func SSHHostKeyFingerprint(source string) (string, error) {
	if strings.HasPrefix(source, "SHA256:") {
		return source, nil
	}
	if source == "" {
		return "", fmt.Errorf("agent: no ssh_host_key is configured")
	}
	document, err := os.ReadFile(source)
	if err != nil {
		return "", fmt.Errorf("agent: cannot read the SSH host key at %s", source)
	}
	publicKey, _, _, _, err := ssh.ParseAuthorizedKey(document)
	if err != nil {
		return "", fmt.Errorf("agent: the SSH host key at %s is not a public key", source)
	}
	return ssh.FingerprintSHA256(publicKey), nil
}
