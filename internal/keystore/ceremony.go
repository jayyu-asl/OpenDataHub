package keystore

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"time"
)

const (
	rootCommonName        = "OpenDataHub Deployment Root CA"
	serialNumberLimitBits = 128
)

type RootCA struct {
	Certificate *x509.Certificate
	Key         *ecdsa.PrivateKey
}

type Request struct {
	Key *ecdsa.PrivateKey
	CSR *x509.CertificateRequest
}

func NewRoot(notBefore, notAfter time.Time) (RootCA, error) {
	key, err := newKey()
	if err != nil {
		return RootCA{}, err
	}
	serial, err := newSerialNumber()
	if err != nil {
		return RootCA{}, err
	}

	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: rootCommonName},
		NotBefore:             notBefore.UTC(),
		NotAfter:              notAfter.UTC(),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            1,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
	}

	certificate, err := createCertificate(template, template, &key.PublicKey, key)
	if err != nil {
		return RootCA{}, err
	}
	return RootCA{Certificate: certificate, Key: key}, nil
}

func NewControllerRequest(dnsName string) (Request, error) {
	if dnsName == "" {
		return Request{}, fmt.Errorf("%w: the controller DNS name is not set", ErrDNSName)
	}

	key, err := newKey()
	if err != nil {
		return Request{}, err
	}
	template := &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: dnsName},
		DNSNames:           []string{dnsName},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}

	der, err := x509.CreateCertificateRequest(rand.Reader, template, key)
	if err != nil {
		return Request{}, fmt.Errorf("%w: it cannot be created: %v", ErrRequest, err)
	}
	request, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return Request{}, fmt.Errorf("%w: it cannot be parsed: %v", ErrRequest, err)
	}
	return Request{Key: key, CSR: request}, nil
}

func SignIntermediate(root RootCA, request *x509.CertificateRequest, notBefore, notAfter time.Time) (*x509.Certificate, error) {
	if request == nil {
		return nil, fmt.Errorf("%w: no request was given", ErrRequest)
	}
	if err := request.CheckSignature(); err != nil {
		return nil, fmt.Errorf("%w: its signature is invalid", ErrRequest)
	}
	if !root.Certificate.IsCA || root.Certificate.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, fmt.Errorf("%w: the signing certificate is not a CA certificate", ErrNotCA)
	}
	if !root.Key.PublicKey.Equal(root.Certificate.PublicKey) {
		return nil, ErrKeyMismatch
	}
	if len(request.DNSNames) == 0 {
		return nil, fmt.Errorf("%w: the request carries no DNS name", ErrDNSName)
	}

	serial, err := newSerialNumber()
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: request.DNSNames[0]},
		DNSNames:              request.DNSNames,
		NotBefore:             notBefore.UTC(),
		NotAfter:              notAfter.UTC(),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
	}

	return createCertificate(template, root.Certificate, request.PublicKey, root.Key)
}

func (r RootCA) CertificatePEM() []byte {
	return EncodeCertificatePEM(r.Certificate)
}

func (r RootCA) KeyPEM() ([]byte, error) {
	return EncodePrivateKeyPEM(r.Key)
}

func (r RootCA) Fingerprint() string {
	return Fingerprint(r.Certificate)
}

func (r Request) KeyPEM() ([]byte, error) {
	return EncodePrivateKeyPEM(r.Key)
}

func (r Request) CSRPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: r.CSR.Raw})
}

func createCertificate(template, parent *x509.Certificate, publicKey any, signer *ecdsa.PrivateKey) (*x509.Certificate, error) {
	der, err := x509.CreateCertificate(rand.Reader, template, parent, publicKey, signer)
	if err != nil {
		return nil, fmt.Errorf("keystore: cannot create a certificate: %w", err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("keystore: cannot parse a created certificate: %w", err)
	}
	return certificate, nil
}

func newKey() (*ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("keystore: cannot generate an ECDSA P-256 key: %w", err)
	}
	return key, nil
}

func newSerialNumber() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), serialNumberLimitBits)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("keystore: cannot draw a serial number: %w", err)
	}
	return serial, nil
}
