package keystoretest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
)

const fixtureWorkFactor = 10

type Material struct {
	Key         *ecdsa.PrivateKey
	Certificate *x509.Certificate
}

func Root(t *testing.T, notBefore, notAfter time.Time) Material {
	t.Helper()

	key := Key(t)
	template := &x509.Certificate{
		SerialNumber:          serial(t),
		Subject:               pkix.Name{CommonName: "Fixture Root CA"},
		NotBefore:             notBefore.UTC(),
		NotAfter:              notAfter.UTC(),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            1,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
	}
	return Material{Key: key, Certificate: issue(t, template, template, &key.PublicKey, key)}
}

func Intermediate(t *testing.T, root Material, dnsName string, notBefore, notAfter time.Time) Material {
	t.Helper()

	key := Key(t)
	template := &x509.Certificate{
		SerialNumber:          serial(t),
		Subject:               pkix.Name{CommonName: dnsName},
		DNSNames:              []string{dnsName},
		NotBefore:             notBefore.UTC(),
		NotAfter:              notAfter.UTC(),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
	}
	return Material{Key: key, Certificate: issue(t, template, root.Certificate, &key.PublicKey, root.Key)}
}

func Leaf(t *testing.T, root Material, dnsName string, notBefore, notAfter time.Time) Material {
	t.Helper()
	return leaf(t, root, dnsName, notBefore, notAfter, x509.ExtKeyUsageServerAuth)
}

func ClientLeaf(t *testing.T, root Material, dnsName string, notBefore, notAfter time.Time) Material {
	t.Helper()
	return leaf(t, root, dnsName, notBefore, notAfter, x509.ExtKeyUsageClientAuth)
}

func leaf(t *testing.T, root Material, dnsName string, notBefore, notAfter time.Time, usage x509.ExtKeyUsage) Material {
	t.Helper()

	key := Key(t)
	template := &x509.Certificate{
		SerialNumber:       serial(t),
		Subject:            pkix.Name{CommonName: dnsName},
		DNSNames:           []string{dnsName},
		NotBefore:          notBefore.UTC(),
		NotAfter:           notAfter.UTC(),
		KeyUsage:           x509.KeyUsageDigitalSignature,
		ExtKeyUsage:        []x509.ExtKeyUsage{usage},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}
	return Material{Key: key, Certificate: issue(t, template, root.Certificate, &key.PublicKey, root.Key)}
}

func Identity(t *testing.T, intermediate, root Material, dnsName string) keystore.Identity {
	t.Helper()
	return IdentityWithGenerations(t, root, dnsName, Generation(t, intermediate, 1, true))
}

func IdentityWithGenerations(t *testing.T, root Material, dnsName string, generations ...keystore.Generation) keystore.Identity {
	t.Helper()

	return keystore.Identity{
		SchemaVersion: keystore.SchemaVersion,
		DNSName:       dnsName,
		CreatedAt:     time.Now().UTC(),
		RootPEM:       string(CertificatePEM(root.Certificate)),
		Intermediates: generations,
	}
}

func Generation(t *testing.T, intermediate Material, number int, active bool) keystore.Generation {
	t.Helper()

	return keystore.Generation{
		Generation:     number,
		KeyPEM:         string(KeyPEM(t, intermediate.Key)),
		CertificatePEM: string(CertificatePEM(intermediate.Certificate)),
		Active:         active,
		NotAfter:       intermediate.Certificate.NotAfter.UTC(),
	}
}

func LegacyIdentity(t *testing.T, intermediate, root Material, dnsName string) LegacyDocument {
	t.Helper()

	return LegacyDocument{
		SchemaVersion:  1,
		DNSName:        dnsName,
		CreatedAt:      time.Now().UTC(),
		PrivateKeyPEM:  string(KeyPEM(t, intermediate.Key)),
		CertificatePEM: string(CertificatePEM(intermediate.Certificate)),
		ChainPEM:       []string{string(CertificatePEM(root.Certificate))},
		RootPEM:        string(CertificatePEM(root.Certificate)),
	}
}

type LegacyDocument struct {
	SchemaVersion  int       `json:"schema_version"`
	DNSName        string    `json:"dns_name"`
	CreatedAt      time.Time `json:"created_at"`
	PrivateKeyPEM  string    `json:"private_key"`
	CertificatePEM string    `json:"certificate"`
	ChainPEM       []string  `json:"chain"`
	RootPEM        string    `json:"root"`
}

func Seal(t *testing.T, path, passphrase string, identity keystore.Identity) {
	t.Helper()
	SealDocument(t, path, passphrase, identity)
}

func SealDocument(t *testing.T, path, passphrase string, value any) {
	t.Helper()

	document, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal the identity: %v", err)
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		t.Fatalf("prepare the passphrase recipient: %v", err)
	}
	recipient.SetWorkFactor(fixtureWorkFactor)

	var sealed bytes.Buffer
	writer, err := age.Encrypt(&sealed, recipient)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if _, err := writer.Write(document); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if err := os.WriteFile(path, sealed.Bytes(), 0o600); err != nil {
		t.Fatalf("write the keystore: %v", err)
	}
}

func Key(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate a key: %v", err)
	}
	return key
}

func KeyPEM(t *testing.T, key *ecdsa.PrivateKey) []byte {
	t.Helper()

	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal a key: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func CertificatePEM(certificate *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw})
}

func issue(t *testing.T, template, parent *x509.Certificate, publicKey any, signer *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()

	der, err := x509.CreateCertificate(rand.Reader, template, parent, publicKey, signer)
	if err != nil {
		t.Fatalf("create a certificate: %v", err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse a certificate: %v", err)
	}
	return certificate
}

func serial(t *testing.T) *big.Int {
	t.Helper()

	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	value, err := rand.Int(rand.Reader, limit)
	if err != nil {
		t.Fatalf("draw a serial number: %v", err)
	}
	return value
}
