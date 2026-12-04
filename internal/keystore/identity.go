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
	"sort"
	"time"
)

const (
	SchemaVersion       = 2
	legacySchemaVersion = 1
	firstGeneration     = 1
)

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
	ErrGeneration        = errors.New("keystore: the intermediate generation is not usable")
	ErrTrustedRoot       = errors.New("keystore: the trusted root is not a CA certificate")
	ErrPublicRoot        = errors.New("keystore: the trusted root is a public CA certificate")
)

type Generation struct {
	Generation     int       `json:"generation"`
	KeyPEM         string    `json:"key_pem"`
	CertificatePEM string    `json:"cert_pem"`
	Active         bool      `json:"active"`
	NotAfter       time.Time `json:"not_after"`
}

type Identity struct {
	SchemaVersion int          `json:"schema_version"`
	DNSName       string       `json:"dns_name"`
	CreatedAt     time.Time    `json:"created_at"`
	RootPEM       string       `json:"root"`
	Intermediates []Generation `json:"intermediates"`
	TrustedRoots  []string     `json:"trusted_roots,omitempty"`
}

type Material struct {
	DNSName        string
	KeyPEM         []byte
	CertificatePEM []byte
	RootPEM        []byte
}

type document struct {
	SchemaVersion  int          `json:"schema_version"`
	DNSName        string       `json:"dns_name"`
	CreatedAt      time.Time    `json:"created_at"`
	RootPEM        string       `json:"root"`
	Intermediates  []Generation `json:"intermediates"`
	TrustedRoots   []string     `json:"trusted_roots"`
	PrivateKeyPEM  string       `json:"private_key"`
	CertificatePEM string       `json:"certificate"`
}

func NewIdentity(material Material, now time.Time) (Identity, error) {
	rootPEM := pemBlocks(material.RootPEM)
	if len(rootPEM) == 0 {
		return Identity{}, fmt.Errorf("%w: the offline root certificate is missing", ErrChain)
	}
	certificate, err := ParseCertificatePEM(material.CertificatePEM)
	if err != nil {
		return Identity{}, err
	}

	identity := Identity{
		SchemaVersion: SchemaVersion,
		DNSName:       material.DNSName,
		CreatedAt:     now.UTC(),
		RootPEM:       rootPEM[len(rootPEM)-1],
		Intermediates: []Generation{{
			Generation:     firstGeneration,
			KeyPEM:         string(material.KeyPEM),
			CertificatePEM: string(material.CertificatePEM),
			Active:         true,
			NotAfter:       certificate.NotAfter.UTC(),
		}},
	}
	if err := validate(identity, now.UTC(), material.DNSName, SystemPublicRoots()); err != nil {
		return Identity{}, err
	}
	return identity, nil
}

func (i Identity) Generations() []Generation {
	generations := make([]Generation, len(i.Intermediates))
	copy(generations, i.Intermediates)
	sort.Slice(generations, func(left, right int) bool {
		return generations[left].Generation < generations[right].Generation
	})
	return generations
}

func (i Identity) Generation(number int) (Generation, bool) {
	for _, generation := range i.Intermediates {
		if generation.Generation == number {
			return generation, true
		}
	}
	return Generation{}, false
}

func (i Identity) ActiveGeneration() (Generation, error) {
	var found Generation
	active := 0
	for _, generation := range i.Intermediates {
		if !generation.Active {
			continue
		}
		active++
		if found.Generation < generation.Generation {
			found = generation
		}
	}
	switch active {
	case 0:
		return Generation{}, fmt.Errorf("%w: no generation is active", ErrGeneration)
	case 1:
		return found, nil
	}
	return Generation{}, fmt.Errorf("%w: %d generations are active", ErrGeneration, active)
}

func (i Identity) NextGeneration() int {
	next := 0
	for _, generation := range i.Intermediates {
		if generation.Generation > next {
			next = generation.Generation
		}
	}
	return next + 1
}

func (i Identity) PrivateKey() (*ecdsa.PrivateKey, error) {
	generation, err := i.ActiveGeneration()
	if err != nil {
		return nil, err
	}
	return generation.PrivateKey()
}

func (i Identity) Certificate() (*x509.Certificate, error) {
	generation, err := i.ActiveGeneration()
	if err != nil {
		return nil, err
	}
	return generation.Certificate()
}

func (i Identity) Root() (*x509.Certificate, error) {
	root, err := ParseCertificatePEM([]byte(i.RootPEM))
	if err != nil {
		return nil, fmt.Errorf("%w: the offline root is not a PEM certificate", ErrCorrupt)
	}
	return root, nil
}

func (i Identity) TrustedRootCertificates() ([]*x509.Certificate, error) {
	roots := make([]*x509.Certificate, 0, len(i.TrustedRoots))
	for _, source := range i.TrustedRoots {
		certificate, err := ParseCertificatePEM([]byte(source))
		if err != nil {
			return nil, fmt.Errorf("%w: a trusted root is not a PEM certificate", ErrCorrupt)
		}
		roots = append(roots, certificate)
	}
	return roots, nil
}

func (i Identity) ChainPEM() []string {
	generation, err := i.ActiveGeneration()
	if err != nil {
		return nil
	}
	chain := []string{generation.CertificatePEM}
	if i.RootPEM != "" {
		chain = append(chain, i.RootPEM)
	}
	return chain
}

func (i Identity) TrustPool(now time.Time) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	root, err := i.Root()
	if err != nil {
		return nil, err
	}
	pool.AddCert(root)

	trusted, err := i.TrustedRootCertificates()
	if err != nil {
		return nil, err
	}
	for _, certificate := range trusted {
		pool.AddCert(certificate)
	}

	for _, generation := range i.Generations() {
		certificate, err := generation.Certificate()
		if err != nil {
			return nil, err
		}
		if now.After(certificate.NotAfter) {
			continue
		}
		pool.AddCert(certificate)
	}
	return pool, nil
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

func (g Generation) PrivateKey() (*ecdsa.PrivateKey, error) {
	return ParsePrivateKeyPEM([]byte(g.KeyPEM))
}

func (g Generation) Certificate() (*x509.Certificate, error) {
	certificate, err := ParseCertificatePEM([]byte(g.CertificatePEM))
	if err != nil {
		return nil, fmt.Errorf("%w: generation %d carries no PEM certificate", ErrCorrupt, g.Generation)
	}
	return certificate, nil
}

func (g Generation) Fingerprint() (string, error) {
	certificate, err := g.Certificate()
	if err != nil {
		return "", err
	}
	return Fingerprint(certificate), nil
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

func upgrade(stored document, now time.Time) (Identity, error) {
	switch stored.SchemaVersion {
	case SchemaVersion:
		return Identity{
			SchemaVersion: SchemaVersion,
			DNSName:       stored.DNSName,
			CreatedAt:     stored.CreatedAt,
			RootPEM:       stored.RootPEM,
			Intermediates: stored.Intermediates,
			TrustedRoots:  stored.TrustedRoots,
		}, nil
	case legacySchemaVersion:
		identity := Identity{
			SchemaVersion: SchemaVersion,
			DNSName:       stored.DNSName,
			CreatedAt:     stored.CreatedAt,
			RootPEM:       stored.RootPEM,
		}
		if stored.CertificatePEM != "" || stored.PrivateKeyPEM != "" {
			certificate, err := ParseCertificatePEM([]byte(stored.CertificatePEM))
			if err != nil {
				return Identity{}, err
			}
			identity.Intermediates = []Generation{{
				Generation:     firstGeneration,
				KeyPEM:         stored.PrivateKeyPEM,
				CertificatePEM: stored.CertificatePEM,
				Active:         true,
				NotAfter:       certificate.NotAfter.UTC(),
			}}
		}
		return identity, nil
	}
	return Identity{}, fmt.Errorf("%w: %d", ErrSchemaVersion, stored.SchemaVersion)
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
