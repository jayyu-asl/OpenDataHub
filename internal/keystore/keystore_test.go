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

func sealedDocument(t *testing.T, value any) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "controller.age")
	keystoretest.SealDocument(t, path, passphrase, value)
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
	if len(opened.Intermediates) != 1 || !opened.Intermediates[0].Active {
		t.Fatalf("generations = %+v, want one active generation", opened.Intermediates)
	}
	if opened.Intermediates[0].KeyPEM != identity.Intermediates[0].KeyPEM {
		t.Error("the private key did not survive the round trip")
	}
	if opened.Intermediates[0].CertificatePEM != identity.Intermediates[0].CertificatePEM {
		t.Error("the certificate did not survive the round trip")
	}
	if !opened.Intermediates[0].NotAfter.Equal(identity.Intermediates[0].NotAfter) {
		t.Errorf("generation expiry = %v, want %v", opened.Intermediates[0].NotAfter, identity.Intermediates[0].NotAfter)
	}
	if opened.RootPEM != identity.RootPEM {
		t.Error("the root did not survive the round trip")
	}

	fingerprint, err := opened.Fingerprint()
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	expected := keystore.Fingerprint(mustCertificate(t, identity.Intermediates[0].CertificatePEM))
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

func TestOpenReadsALegacyDocumentAsASingleActiveGeneration(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	path := sealedDocument(t, keystoretest.LegacyIdentity(t, intermediate, root, dnsName))

	opened, err := keystore.Open(context.Background(), path, passphrase, keystore.ExpectedDNSName(dnsName))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if opened.SchemaVersion != keystore.SchemaVersion {
		t.Fatalf("schema version = %d, want the upgraded %d", opened.SchemaVersion, keystore.SchemaVersion)
	}
	if len(opened.Intermediates) != 1 {
		t.Fatalf("generations = %d, want the single legacy generation", len(opened.Intermediates))
	}
	generation := opened.Intermediates[0]
	if !generation.Active || generation.Generation != 1 {
		t.Fatalf("generation = %+v, want generation 1 active", generation)
	}
	if generation.CertificatePEM != string(keystoretest.CertificatePEM(intermediate.Certificate)) {
		t.Fatal("the legacy certificate is not the generation certificate")
	}
	if generation.KeyPEM != string(keystoretest.KeyPEM(t, intermediate.Key)) {
		t.Fatal("the legacy private key is not the generation key")
	}
	if !generation.NotAfter.Equal(intermediate.Certificate.NotAfter.UTC()) {
		t.Fatalf("generation expiry = %v, want %v", generation.NotAfter, intermediate.Certificate.NotAfter)
	}
	if len(opened.TrustedRoots) != 0 {
		t.Fatalf("trusted roots = %d, want none in a legacy document", len(opened.TrustedRoots))
	}
	active, err := opened.ActiveGeneration()
	if err != nil {
		t.Fatalf("active generation: %v", err)
	}
	if active.Generation != 1 {
		t.Fatalf("active generation = %d, want 1", active.Generation)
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
	identity.Intermediates[0].KeyPEM = string(keystoretest.KeyPEM(t, keystoretest.Key(t)))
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

func TestOpenRefusesAGenerationThatDoesNotLeadToTheRoot(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	otherRoot := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))

	cases := []struct {
		name     string
		identity keystore.Identity
	}{
		{
			name:     "the generation is signed by another root",
			identity: keystoretest.Identity(t, intermediate, otherRoot, dnsName),
		},
		{
			name: "the recorded expiry contradicts the certificate",
			identity: func() keystore.Identity {
				identity := keystoretest.Identity(t, intermediate, root, dnsName)
				identity.Intermediates[0].NotAfter = now.AddDate(1, 0, 0)
				return identity
			}(),
		},
		{
			name: "no generation is present",
			identity: func() keystore.Identity {
				identity := keystoretest.Identity(t, intermediate, root, dnsName)
				identity.Intermediates = nil
				return identity
			}(),
		},
		{
			name: "two generations are active",
			identity: func() keystore.Identity {
				identity := keystoretest.Identity(t, intermediate, root, dnsName)
				identity.Intermediates = append(identity.Intermediates, keystoretest.Generation(t, intermediate, 2, true))
				return identity
			}(),
		},
		{
			name: "no generation is active",
			identity: func() keystore.Identity {
				identity := keystoretest.Identity(t, intermediate, root, dnsName)
				identity.Intermediates[0].Active = false
				return identity
			}(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := sealedFixture(t, tc.identity)

			_, err := keystore.Open(context.Background(), path, passphrase)
			if !errors.Is(err, keystore.ErrChain) && !errors.Is(err, keystore.ErrGeneration) {
				t.Fatalf("err = %v, want the chain or generation refusal", err)
			}
		})
	}
}

func TestRotateImportsTheNextGenerationAndKeepsTheFirst(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	first := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	second := keystoretest.Intermediate(t, root, dnsName, now, now.AddDate(2, 0, 0))
	path := sealedFixture(t, keystoretest.Identity(t, first, root, dnsName))

	rotated, generation, err := keystore.Rotate(context.Background(), path, passphrase,
		keystoretest.KeyPEM(t, second.Key), keystoretest.CertificatePEM(second.Certificate))
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if generation.Generation != 2 || !generation.Active {
		t.Fatalf("imported generation = %+v, want generation 2 active", generation)
	}

	opened, err := keystore.Open(context.Background(), path, passphrase, keystore.ExpectedDNSName(dnsName))
	if err != nil {
		t.Fatalf("open after rotating: %v", err)
	}
	if len(opened.Intermediates) != 2 {
		t.Fatalf("generations = %d, want both generations", len(opened.Intermediates))
	}
	active, err := opened.ActiveGeneration()
	if err != nil {
		t.Fatalf("active generation: %v", err)
	}
	if active.Generation != 2 {
		t.Fatalf("active generation = %d, want 2", active.Generation)
	}
	firstGeneration, found := opened.Generation(1)
	if !found {
		t.Fatal("the rotated keystore forgot generation 1")
	}
	if firstGeneration.Active {
		t.Fatal("generation 1 is still active after the rotation")
	}
	if firstGeneration.CertificatePEM != string(keystoretest.CertificatePEM(first.Certificate)) {
		t.Fatal("generation 1 no longer carries the first certificate")
	}

	pool, err := opened.TrustPool(now)
	if err != nil {
		t.Fatalf("trust pool: %v", err)
	}
	firstLeaf := keystoretest.ClientLeaf(t, first, "node-a.example.test", now.Add(-time.Hour), now.Add(time.Hour))
	secondLeaf := keystoretest.ClientLeaf(t, second, "node-a.example.test", now.Add(-time.Hour), now.Add(time.Hour))
	for name, leaf := range map[string]*x509.Certificate{"generation 1": firstLeaf.Certificate, "generation 2": secondLeaf.Certificate} {
		if _, err := leaf.Verify(x509.VerifyOptions{
			Roots:       pool,
			CurrentTime: now,
			KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}); err != nil {
			t.Fatalf("a leaf signed by %s does not verify against the trust set: %v", name, err)
		}
	}
	if rotated.DNSName != dnsName {
		t.Fatalf("dns name = %q", rotated.DNSName)
	}
}

func TestRotateRefusesAGenerationThatIsNotAnIntermediate(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	otherRoot := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	elsewhere := keystoretest.Intermediate(t, otherRoot, dnsName, now, now.AddDate(2, 0, 0))
	leaf := keystoretest.Leaf(t, root, dnsName, now, now.AddDate(2, 0, 0))
	expired := keystoretest.Intermediate(t, root, dnsName, now.AddDate(0, 0, -30), now.Add(-time.Hour))
	otherName := keystoretest.Intermediate(t, root, "other.example.test", now, now.AddDate(2, 0, 0))
	path := sealedFixture(t, keystoretest.Identity(t, intermediate, root, dnsName))

	cases := []struct {
		name     string
		material keystoretest.Material
		expect   error
	}{
		{name: "signed by another root", material: elsewhere, expect: keystore.ErrChain},
		{name: "not a CA", material: leaf, expect: keystore.ErrNotCA},
		{name: "expired", material: expired, expect: keystore.ErrExpired},
		{name: "another DNS name", material: otherName, expect: keystore.ErrDNSName},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, generation, err := keystore.Rotate(context.Background(), path, passphrase,
				keystoretest.KeyPEM(t, tc.material.Key), keystoretest.CertificatePEM(tc.material.Certificate))
			if !errors.Is(err, tc.expect) {
				t.Fatalf("err = %v, want %v", err, tc.expect)
			}
			if generation.Generation != 0 {
				t.Fatalf("a refused rotation returned generation %d", generation.Generation)
			}
			opened, openErr := keystore.Open(context.Background(), path, passphrase)
			if openErr != nil {
				t.Fatalf("open after a refused rotation: %v", openErr)
			}
			if len(opened.Intermediates) != 1 {
				t.Fatalf("a refused rotation added generation %+v", opened.Intermediates)
			}
		})
	}
}

func TestTrustAdmitsACustomerRoot(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	customer := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	path := sealedFixture(t, keystoretest.Identity(t, intermediate, root, dnsName))

	if _, err := keystore.Trust(context.Background(), path, passphrase, keystoretest.CertificatePEM(customer.Certificate)); err != nil {
		t.Fatalf("trust: %v", err)
	}
	opened, err := keystore.Open(context.Background(), path, passphrase)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if len(opened.TrustedRoots) != 1 {
		t.Fatalf("trusted roots = %d, want the customer root", len(opened.TrustedRoots))
	}
	trusted, err := opened.TrustedRootCertificates()
	if err != nil {
		t.Fatalf("trusted roots: %v", err)
	}
	if !bytes.Equal(trusted[0].Raw, customer.Certificate.Raw) {
		t.Fatal("the admitted root is not the customer root")
	}

	pool, err := opened.TrustPool(now)
	if err != nil {
		t.Fatalf("trust pool: %v", err)
	}
	leaf := keystoretest.ClientLeaf(t, customer, "node-a.example.test", now.Add(-time.Hour), now.Add(time.Hour))
	if _, err := leaf.Certificate.Verify(x509.VerifyOptions{
		Roots:       pool,
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		t.Fatalf("the customer-signed leaf does not verify against the trust set: %v", err)
	}

	admitted, err := keystore.Trust(context.Background(), path, passphrase, keystoretest.CertificatePEM(customer.Certificate))
	if err != nil {
		t.Fatalf("repeat trust: %v", err)
	}
	if len(admitted.TrustedRoots) != 1 {
		t.Fatalf("a repeated trust admitted the root twice: %d", len(admitted.TrustedRoots))
	}
}

func TestTrustRefusesAPublicRoot(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	public := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	path := sealedFixture(t, keystoretest.Identity(t, intermediate, root, dnsName))

	pool := x509.NewCertPool()
	pool.AddCert(public.Certificate)
	options := []keystore.Option{keystore.WithPublicRoots(keystore.NewPublicRoots(pool))}

	_, err := keystore.Trust(context.Background(), path, passphrase, keystoretest.CertificatePEM(public.Certificate), options...)
	if !errors.Is(err, keystore.ErrPublicRoot) {
		t.Fatalf("err = %v, want the public-root refusal", err)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("a refused trust removed the keystore: %v", statErr)
	}
	opened, err := keystore.Open(context.Background(), path, passphrase)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if len(opened.TrustedRoots) != 0 {
		t.Fatalf("a refused trust admitted %d roots", len(opened.TrustedRoots))
	}

	_, err = keystore.Open(context.Background(), path, passphrase, options...)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
}

func TestOpenRefusesAPublicRootInTheTrustSet(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	public := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))

	identity := keystoretest.Identity(t, intermediate, root, dnsName)
	identity.TrustedRoots = []string{string(keystoretest.CertificatePEM(public.Certificate))}
	path := sealedFixture(t, identity)

	pool := x509.NewCertPool()
	pool.AddCert(public.Certificate)
	_, err := keystore.Open(context.Background(), path, passphrase, keystore.WithPublicRoots(keystore.NewPublicRoots(pool)))
	if !errors.Is(err, keystore.ErrPublicRoot) {
		t.Fatalf("err = %v, want the public-root refusal", err)
	}
}

func TestTrustRefusesANonCACertificate(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	leaf := keystoretest.ClientLeaf(t, root, "node-a.example.test", now.Add(-time.Hour), now.Add(time.Hour))
	path := sealedFixture(t, keystoretest.Identity(t, intermediate, root, dnsName))

	_, err := keystore.Trust(context.Background(), path, passphrase, keystoretest.CertificatePEM(leaf.Certificate))
	if !errors.Is(err, keystore.ErrTrustedRoot) {
		t.Fatalf("err = %v, want the trusted-root refusal", err)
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
	if opened.Intermediates[0].CertificatePEM != replacement.Intermediates[0].CertificatePEM {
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
