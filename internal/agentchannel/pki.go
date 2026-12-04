package agentchannel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/url"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/pki"
)

const clockSkew = time.Minute

type issuedLeaf struct {
	Certificate *x509.Certificate
	PrivateKey  *ecdsa.PrivateKey
	Issuer      keystore.Generation
	Serial      string
}

func signServerLeaf(identity keystore.Identity, now time.Time) (issuedLeaf, error) {
	generation, err := identity.ActiveGeneration()
	if err != nil {
		return issuedLeaf{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return issuedLeaf{}, fmt.Errorf("agentchannel: cannot generate the server key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return issuedLeaf{}, err
	}
	template := &x509.Certificate{
		SerialNumber:       serial,
		Subject:            pkix.Name{CommonName: identity.DNSName},
		DNSNames:           []string{identity.DNSName},
		NotBefore:          now.UTC().Add(-clockSkew),
		NotAfter:           now.UTC().Add(pki.LeafLifetime),
		KeyUsage:           x509.KeyUsageDigitalSignature,
		ExtKeyUsage:        []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}
	certificate, err := issue(generation, template, &key.PublicKey)
	if err != nil {
		return issuedLeaf{}, err
	}
	return issuedLeaf{Certificate: certificate, PrivateKey: key, Issuer: generation, Serial: certificate.SerialNumber.String()}, nil
}

func signAgentCertificate(identity keystore.Identity, now time.Time, agentID string, publicKey *ecdsa.PublicKey) (issuedLeaf, error) {
	if publicKey == nil || publicKey.Curve != elliptic.P256() {
		return issuedLeaf{}, fmt.Errorf("%w: the request carries no ECDSA P-256 public key", ErrInvalidCSR)
	}
	generation, err := identity.ActiveGeneration()
	if err != nil {
		return issuedLeaf{}, err
	}
	identifier, err := url.Parse("odh://agent/" + agentID)
	if err != nil {
		return issuedLeaf{}, fmt.Errorf("agentchannel: cannot build the agent identity URI: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return issuedLeaf{}, err
	}
	template := &x509.Certificate{
		SerialNumber:       serial,
		Subject:            pkix.Name{CommonName: "agent:" + agentID},
		NotBefore:          now.UTC().Add(-clockSkew),
		NotAfter:           now.UTC().Add(pki.LeafLifetime),
		KeyUsage:           x509.KeyUsageDigitalSignature,
		ExtKeyUsage:        []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:               []*url.URL{identifier},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}
	certificate, err := issue(generation, template, publicKey)
	if err != nil {
		return issuedLeaf{}, err
	}
	return issuedLeaf{Certificate: certificate, Issuer: generation, Serial: certificate.SerialNumber.String()}, nil
}

func issue(generation keystore.Generation, template *x509.Certificate, publicKey *ecdsa.PublicKey) (*x509.Certificate, error) {
	issuer, err := generation.Certificate()
	if err != nil {
		return nil, err
	}
	issuerKey, err := generation.PrivateKey()
	if err != nil {
		return nil, err
	}
	der, err := x509.CreateCertificate(rand.Reader, template, issuer, publicKey, issuerKey)
	if err != nil {
		return nil, fmt.Errorf("agentchannel: cannot sign the leaf: %w", err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("agentchannel: cannot read the signed leaf: %w", err)
	}
	return certificate, nil
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("agentchannel: cannot draw a serial number: %w", err)
	}
	return serial, nil
}

func encodeCertificatePEM(certificate *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw})
}
