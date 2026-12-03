package keystore

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"time"
)

const SchemaVersion = 1

var (
	ErrNotFound          = errors.New("keystore: no keystore at the configured path")
	ErrUnreadable        = errors.New("keystore: the keystore cannot be read")
	ErrPassphraseMissing = errors.New("keystore: ODH_KEYSTORE_PASSPHRASE is not set")
	ErrPassphrase        = errors.New("keystore: the passphrase does not open the keystore")
	ErrCorrupt           = errors.New("keystore: the keystore payload is not readable")
	ErrSchemaVersion     = errors.New("keystore: unsupported schema version")
	ErrKeyMismatch       = errors.New("keystore: the private key does not match the certificate")
	ErrNotCA             = errors.New("keystore: the certificate is not a controller CA certificate")
	ErrChain             = errors.New("keystore: the certificate chain does not lead to the offline root")
	ErrExpired           = errors.New("keystore: the certificate is outside its validity period")
	ErrDNSName           = errors.New("keystore: the certificate does not carry the controller DNS name")
	ErrRequest           = errors.New("keystore: the certificate request is not usable")
	ErrWrite             = errors.New("keystore: the keystore cannot be written")
)

type Identity struct {
	SchemaVersion  int       `json:"schema_version"`
	DNSName        string    `json:"dns_name"`
	CreatedAt      time.Time `json:"created_at"`
	PrivateKeyPEM  string    `json:"private_key"`
	CertificatePEM string    `json:"certificate"`
	ChainPEM       []string  `json:"chain"`
	RootPEM        string    `json:"root"`
}

type Material struct {
	DNSName        string
	KeyPEM         []byte
	CertificatePEM []byte
	RootPEM        []byte
}

func NewIdentity(material Material, now time.Time) (Identity, error) {
	chain := pemBlocks(material.RootPEM)
	if len(chain) == 0 {
		return Identity{}, fmt.Errorf("%w: the offline root certificate is missing", ErrChain)
	}

	identity := Identity{
		SchemaVersion:  SchemaVersion,
		DNSName:        material.DNSName,
		CreatedAt:      now.UTC(),
		PrivateKeyPEM:  string(material.KeyPEM),
		CertificatePEM: string(material.CertificatePEM),
		ChainPEM:       chain,
		RootPEM:        chain[len(chain)-1],
	}
	if err := validate(identity, now.UTC(), material.DNSName); err != nil {
		return Identity{}, err
	}
	return identity, nil
}

func (i Identity) PrivateKey() (*ecdsa.PrivateKey, error) {
	return ParsePrivateKeyPEM([]byte(i.PrivateKeyPEM))
}

func (i Identity) Certificate() (*x509.Certificate, error) {
	certificate, err := ParseCertificatePEM([]byte(i.CertificatePEM))
	if err != nil {
		return nil, fmt.Errorf("%w: the controller certificate is not a PEM certificate", ErrCorrupt)
	}
	return certificate, nil
}

func (i Identity) Root() (*x509.Certificate, error) {
	root, err := ParseCertificatePEM([]byte(i.RootPEM))
	if err != nil {
		return nil, fmt.Errorf("%w: the offline root is not a PEM certificate", ErrCorrupt)
	}
	return root, nil
}

func (i Identity) Chain() ([]*x509.Certificate, error) {
	if len(i.ChainPEM) == 0 {
		return nil, fmt.Errorf("%w: the document carries no chain", ErrChain)
	}

	chain := make([]*x509.Certificate, 0, len(i.ChainPEM))
	for _, source := range i.ChainPEM {
		certificate, err := ParseCertificatePEM([]byte(source))
		if err != nil {
			return nil, fmt.Errorf("%w: a chain entry is not a PEM certificate", ErrCorrupt)
		}
		chain = append(chain, certificate)
	}
	return chain, nil
}

func (i Identity) Fingerprint() (string, error) {
	certificate, err := i.Certificate()
	if err != nil {
		return "", err
	}
	return Fingerprint(certificate), nil
}

func (i Identity) ExpiresAt() (time.Time, error) {
	certificate, err := i.Certificate()
	if err != nil {
		return time.Time{}, err
	}
	return certificate.NotAfter.UTC(), nil
}

func Fingerprint(certificate *x509.Certificate) string {
	digest := sha256.Sum256(certificate.Raw)
	return hex.EncodeToString(digest[:])
}

func ParseCertificatePEM(source []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(source)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("keystore: a certificate is not a PEM CERTIFICATE block")
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("keystore: a certificate cannot be parsed: %w", err)
	}
	return certificate, nil
}

func ParsePrivateKeyPEM(source []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(source)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("%w: the private key is not a PKCS#8 PEM block", ErrCorrupt)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: the private key cannot be parsed: %v", ErrCorrupt, err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%w: the private key is not an ECDSA P-256 key", ErrCorrupt)
	}
	return key, nil
}

func ParseRequestPEM(source []byte) (*x509.CertificateRequest, error) {
	block, _ := pem.Decode(source)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return nil, fmt.Errorf("%w: the request is not a PEM CERTIFICATE REQUEST block", ErrRequest)
	}
	request, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: the request cannot be parsed: %v", ErrRequest, err)
	}
	return request, nil
}

func EncodeCertificatePEM(certificate *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw})
}

func EncodePrivateKeyPEM(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("keystore: cannot encode the private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func pemBlocks(source []byte) []string {
	var blocks []string
	for {
		block, rest := pem.Decode(source)
		if block == nil {
			return blocks
		}
		source = rest
		if block.Type != "CERTIFICATE" {
			continue
		}
		blocks = append(blocks, string(pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: block.Bytes})))
	}
}
