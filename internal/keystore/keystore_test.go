package keystore_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
)

const (
	passphrase = "a passphrase only the operator holds"
	dnsName    = "controller.example.test"
)

func fixture(t *testing.T) keystore.Identity {
	t.Helper()

	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	return keystoretest.Identity(t, intermediate, root, dnsName)
}

func sealedFixture(t *testing.T, identity keystore.Identity) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "controller.age")
	keystoretest.Seal(t, path, passphrase, identity)
	return path
}

func TestSealAndOpenRoundTrip(t *testing.T) {
	identity := fixture(t)
	path := filepath.Join(t.TempDir(), "controller.age")
	if err := keystore.Seal(context.Background(), path, passphrase, identity); err != nil {
		t.Fatalf("seal: %v", err)
	}

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the keystore: %v", err)
	}
	if bytes.Contains(source, []byte("PRIVATE KEY")) {
		t.Fatal("the sealed keystore carries the private key in the clear")
	}
	if bytes.Contains(source, []byte(passphrase)) {
		t.Fatal("the sealed keystore carries the passphrase")
	}

	opened, err := keystore.Open(context.Background(), path, passphrase, keystore.ExpectedDNSName(dnsName))
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	if opened.SchemaVersion != keystore.SchemaVersion {
		t.Errorf("schema version = %d", opened.SchemaVersion)
	}
	if opened.DNSName != dnsName {
		t.Errorf("dns name = %q", opened.DNSName)
	}
	if opened.PrivateKeyPEM != identity.PrivateKeyPEM {
		t.Error("the private key did not survive the round trip")
	}
	if opened.CertificatePEM != identity.CertificatePEM {
		t.Error("the certificate did not survive the round trip")
	}
	if len(opened.ChainPEM) != len(identity.ChainPEM) || opened.ChainPEM[0] != identity.ChainPEM[0] {
		t.Error("the chain did not survive the round trip")
	}
	if opened.RootPEM != identity.RootPEM {
		t.Error("the root did not survive the round trip")
	}

	fingerprint, err := opened.Fingerprint()
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	expected := keystore.Fingerprint(mustCertificate(t, identity.CertificatePEM))
	if fingerprint != expected {
		t.Errorf("fingerprint = %s, want %s", fingerprint, expected)
	}
}

func TestSealWritesAFileOnlyItsOwnerCanRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "controller.age")
	if err := keystore.Seal(context.Background(), path, passphrase, fixture(t)); err != nil {
		t.Fatalf("seal: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
}

func TestOpenRefusesAWrongPassphrase(t *testing.T) {
	path := sealedFixture(t, fixture(t))

	_, err := keystore.Open(context.Background(), path, "not the passphrase")
	if !errors.Is(err, keystore.ErrPassphrase) {
		t.Fatalf("err = %v, want the wrong-passphrase refusal", err)
	}
}

func TestOpenRefusesACorruptPayload(t *testing.T) {
	valid := sealedFixture(t, fixture(t))
	source, err := os.ReadFile(valid)
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	cases := []struct {
		name    string
		payload []byte
	}{
		{name: "truncated", payload: source[:len(source)/2]},
		{name: "empty", payload: nil},
		{name: "not age", payload: []byte("this is not an age payload at all\n")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "controller.age")
			if err := os.WriteFile(path, tc.payload, 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}

			_, err := keystore.Open(context.Background(), path, passphrase)
			if !errors.Is(err, keystore.ErrCorrupt) {
				t.Fatalf("err = %v, want the corrupt-payload refusal", err)
			}
		})
	}
}

func TestOpenRefusesAMissingKeystore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "controller.age")

	_, err := keystore.Open(context.Background(), path, passphrase)
	if !errors.Is(err, keystore.ErrNotFound) {
		t.Fatalf("err = %v, want the missing-keystore refusal", err)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("opening a missing keystore created a replacement identity")
	}
}

func TestOpenRefusesWithoutAPassphrase(t *testing.T) {
	path := sealedFixture(t, fixture(t))

	_, err := keystore.Open(context.Background(), path, "")
	if !errors.Is(err, keystore.ErrPassphraseMissing) {
		t.Fatalf("err = %v, want the missing-passphrase refusal", err)
	}
}

func TestOpenRefusesAMismatchedKeyAndCertificate(t *testing.T) {
	identity := fixture(t)
	identity.PrivateKeyPEM = string(keystoretest.KeyPEM(t, keystoretest.Key(t)))
	path := sealedFixture(t, identity)

	_, err := keystore.Open(context.Background(), path, passphrase)
	if !errors.Is(err, keystore.ErrKeyMismatch) {
		t.Fatalf("err = %v, want the key-mismatch refusal", err)
	}
}

func TestOpenRefusesANonCACertificate(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	leaf := keystoretest.Leaf(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	path := sealedFixture(t, keystoretest.Identity(t, leaf, root, dnsName))

	_, err := keystore.Open(context.Background(), path, passphrase)
	if !errors.Is(err, keystore.ErrNotCA) {
		t.Fatalf("err = %v, want the non-CA refusal", err)
	}
}

func TestOpenRefusesACertificateOutsideItsLifetime(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))

	cases := []struct {
		name      string
		notBefore time.Time
		notAfter  time.Time
	}{
		{name: "expired", notBefore: now.AddDate(0, 0, -30), notAfter: now.Add(-time.Minute)},
		{name: "not yet valid", notBefore: now.Add(time.Hour), notAfter: now.AddDate(0, 0, 30)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			intermediate := keystoretest.Intermediate(t, root, dnsName, tc.notBefore, tc.notAfter)
			path := sealedFixture(t, keystoretest.Identity(t, intermediate, root, dnsName))

			_, err := keystore.Open(context.Background(), path, passphrase)
			if !errors.Is(err, keystore.ErrExpired) {
				t.Fatalf("err = %v, want the expiry refusal", err)
			}
		})
	}
}

func TestOpenRefusesACertificateWithoutTheControllerDNSName(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, "other.example.test", now.Add(-time.Hour), now.AddDate(2, 0, 0))

	cases := []struct {
		name      string
		identity  keystore.Identity
		expectDNS []keystore.Option
	}{
		{
			name:     "the certificate does not name the controller",
			identity: keystoretest.Identity(t, intermediate, root, dnsName),
		},
		{
			name:      "the configuration names another controller",
			identity:  keystoretest.Identity(t, intermediate, root, "other.example.test"),
			expectDNS: []keystore.Option{keystore.ExpectedDNSName(dnsName)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := sealedFixture(t, tc.identity)

			_, err := keystore.Open(context.Background(), path, passphrase, tc.expectDNS...)
			if !errors.Is(err, keystore.ErrDNSName) {
				t.Fatalf("err = %v, want the DNS-name refusal", err)
			}
		})
	}
}

func TestOpenRefusesAChainThatDoesNotLeadToTheRoot(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	otherRoot := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))

	cases := []struct {
		name     string
		identity keystore.Identity
	}{
		{
			name:     "the certificate is signed by another root",
			identity: keystoretest.Identity(t, intermediate, otherRoot, dnsName),
		},
		{
			name: "the chain does not end at the offline root",
			identity: func() keystore.Identity {
				identity := keystoretest.Identity(t, intermediate, root, dnsName)
				identity.ChainPEM = []string{identity.CertificatePEM}
				return identity
			}(),
		},
		{
			name: "the certificate and the chain are reversed",
			identity: func() keystore.Identity {
				identity := keystoretest.Identity(t, intermediate, root, dnsName)
				identity.ChainPEM = []string{identity.RootPEM, identity.CertificatePEM}
				return identity
			}(),
		},
		{
			name: "the chain is empty",
			identity: func() keystore.Identity {
				identity := keystoretest.Identity(t, intermediate, root, dnsName)
				identity.ChainPEM = nil
				return identity
			}(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := sealedFixture(t, tc.identity)

			_, err := keystore.Open(context.Background(), path, passphrase)
			if !errors.Is(err, keystore.ErrChain) {
				t.Fatalf("err = %v, want the chain refusal", err)
			}
		})
	}
}

func TestSealReplacesTheKeystoreAtomically(t *testing.T) {
	identity := fixture(t)
	directory := t.TempDir()
	path := filepath.Join(directory, "controller.age")

	if err := keystore.Seal(context.Background(), path, passphrase, identity); err != nil {
		t.Fatalf("seal: %v", err)
	}

	replacement := fixture(t)
	if err := keystore.Seal(context.Background(), path, passphrase, replacement); err != nil {
		t.Fatalf("reseal: %v", err)
	}

	opened, err := keystore.Open(context.Background(), path, passphrase)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if opened.CertificatePEM != replacement.CertificatePEM {
		t.Fatal("the keystore still carries the replaced identity")
	}

	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read the directory: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "controller.age" {
		t.Fatalf("the directory carries %d entries, want only the keystore", len(entries))
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o after the replace, want 600", mode)
	}
}

func TestTheOfflineCeremonyProducesAControllerIdentity(t *testing.T) {
	now := time.Now().UTC()
	root, err := keystore.NewRoot(now.Add(-time.Hour), now.AddDate(10, 0, 0))
	if err != nil {
		t.Fatalf("root: %v", err)
	}
	if !root.Certificate.IsCA || root.Certificate.MaxPathLen != 1 || root.Certificate.MaxPathLenZero {
		t.Fatalf("the root is not a CA with a path length of one")
	}

	request, err := keystore.NewControllerRequest(dnsName)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	parsed, err := keystore.ParseRequestPEM(request.CSRPEM())
	if err != nil {
		t.Fatalf("parse the request: %v", err)
	}
	if len(parsed.DNSNames) != 1 || parsed.DNSNames[0] != dnsName {
		t.Fatalf("the request names %v", parsed.DNSNames)
	}

	certificate, err := keystore.SignIntermediate(root, parsed, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if !certificate.IsCA || !certificate.MaxPathLenZero || certificate.MaxPathLen != 0 {
		t.Fatal("the intermediate is not a CA with a path length of zero")
	}
	if certificate.KeyUsage&x509.KeyUsageCertSign == 0 || certificate.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		t.Fatal("the intermediate cannot sign and authenticate")
	}

	keyPEM, err := request.KeyPEM()
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	identity, err := keystore.NewIdentity(keystore.Material{
		DNSName:        dnsName,
		KeyPEM:         keyPEM,
		CertificatePEM: keystore.EncodeCertificatePEM(certificate),
		RootPEM:        root.CertificatePEM(),
	}, now)
	if err != nil {
		t.Fatalf("identity: %v", err)
	}

	path := sealedFixture(t, identity)
	opened, err := keystore.Open(context.Background(), path, passphrase, keystore.ExpectedDNSName(dnsName))
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(root.Certificate)
	intermediates := x509.NewCertPool()
	intermediates.AddCert(root.Certificate)
	chain, err := opened.Certificate()
	if err != nil {
		t.Fatalf("certificate: %v", err)
	}
	if _, err := chain.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: intermediates,
		CurrentTime:   now,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}); err != nil {
		t.Fatalf("verify the chain: %v", err)
	}

	if bytes.Contains([]byte(opened.RootPEM), []byte("PRIVATE KEY")) {
		t.Fatal("the offline root key was sealed into the keystore")
	}
}

func mustCertificate(t *testing.T, source string) *x509.Certificate {
	t.Helper()

	certificate, err := keystore.ParseCertificatePEM([]byte(source))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return certificate
}
