package cli_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
)

const (
	ceremonyDNSName    = "controller.example.test"
	ceremonyPassphrase = "a passphrase only the operator holds"
	plaintextKeyMarker = "PRIVATE KEY"
)

type ceremony struct {
	root     string
	rootDir  string
	hostDir  string
	keystore string
	csr      string
	cert     string
	key      string
}

func newCeremony(t *testing.T) ceremony {
	t.Helper()

	base := t.TempDir()
	t.Setenv(config.EnvKeystorePassphrase, ceremonyPassphrase)

	host := filepath.Join(base, "manager")
	if err := os.MkdirAll(host, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	return ceremony{
		root:     base,
		rootDir:  filepath.Join(base, "offline"),
		hostDir:  host,
		keystore: filepath.Join(host, "controller.age"),
		csr:      filepath.Join(host, "controller.csr"),
		cert:     filepath.Join(host, "controller.crt"),
		key:      filepath.Join(host, "controller.key"),
	}
}

func (c ceremony) runRoot(t *testing.T) string {
	t.Helper()

	stdout, stderr, err := execute(t, "ca", "root", "--out", c.rootDir)
	if err != nil {
		t.Fatalf("ca root: %v\n%s", err, stderr)
	}
	return stdout
}

func (c ceremony) runRequest(t *testing.T) {
	t.Helper()

	if _, stderr, err := execute(t, "ca", "request", "--dir", c.hostDir, "--dns", ceremonyDNSName); err != nil {
		t.Fatalf("ca request: %v\n%s", err, stderr)
	}
}

func (c ceremony) runSign(t *testing.T, rootDir string, args ...string) string {
	t.Helper()

	arguments := append([]string{"ca", "sign", "--root", rootDir, "--csr", c.csr, "--out", c.cert}, args...)
	stdout, stderr, err := execute(t, arguments...)
	if err != nil {
		t.Fatalf("ca sign: %v\n%s", err, stderr)
	}
	return stdout
}

func (c ceremony) runImport(t *testing.T, rootDir string, args ...string) (string, string, error) {
	t.Helper()

	arguments := append([]string{
		"ca", "import",
		"--keystore", c.keystore,
		"--key", c.key,
		"--cert", c.cert,
		"--root", filepath.Join(rootDir, "root.crt"),
		"--dns", ceremonyDNSName,
	}, args...)
	return execute(t, arguments...)
}

func TestTheOfflineCeremonySealsAControllerIdentity(t *testing.T) {
	ceremony := newCeremony(t)

	stdout := ceremony.runRoot(t)
	if path := outputField(t, stdout, "certificate"); path != filepath.Join(ceremony.rootDir, "root.crt") {
		t.Fatalf("root certificate path = %q", path)
	}
	if fingerprint := outputField(t, stdout, "fingerprint"); len(fingerprint) != 64 {
		t.Fatalf("root fingerprint = %q", fingerprint)
	}
	requireMode(t, filepath.Join(ceremony.rootDir, "root.key"), 0o600)
	requireMode(t, filepath.Join(ceremony.rootDir, "root.crt"), 0o644)

	ceremony.runRequest(t)
	requireMode(t, ceremony.key, 0o600)
	requireMode(t, ceremony.csr, 0o644)
	requireNoPrivateKey(t, ceremony.csr)

	if _, stderr, err := execute(t, "ca", "sign", "--root", ceremony.rootDir, "--csr", ceremony.csr, "--out", ceremony.cert); err != nil {
		t.Fatalf("ca sign: %v\n%s", err, stderr)
	}
	requireNoPrivateKey(t, ceremony.cert)

	imported, stderr, err := ceremony.runImport(t, ceremony.rootDir)
	if err != nil {
		t.Fatalf("ca import: %v\n%s", err, stderr)
	}
	if _, statErr := os.Stat(ceremony.key); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("ca import left the plaintext private key on the Manager host")
	}
	requireNoPrivateKey(t, imported)
	requireNoPrivateKey(t, stderr)

	identity, err := keystore.Open(context.Background(), ceremony.keystore, ceremonyPassphrase, keystore.ExpectedDNSName(ceremonyDNSName))
	if err != nil {
		t.Fatalf("open the sealed keystore: %v", err)
	}
	if identity.DNSName != ceremonyDNSName {
		t.Fatalf("dns name = %q", identity.DNSName)
	}

	certificate, err := identity.Certificate()
	if err != nil {
		t.Fatalf("certificate: %v", err)
	}
	if !certificate.IsCA || !certificate.MaxPathLenZero {
		t.Fatal("the sealed certificate is not an intermediate with a path length of zero")
	}
	if certificate.KeyUsage&x509.KeyUsageCertSign == 0 || certificate.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		t.Fatal("the sealed certificate cannot sign and authenticate")
	}
	if err := certificate.VerifyHostname(ceremonyDNSName); err != nil {
		t.Fatalf("the sealed certificate does not name the controller: %v", err)
	}

	root, err := identity.Root()
	if err != nil {
		t.Fatalf("root: %v", err)
	}
	if !root.IsCA || root.MaxPathLen != 1 || root.MaxPathLenZero {
		t.Fatal("the offline root is not a CA with a path length of one")
	}
	if !bytes.Equal(root.RawSubject, root.RawIssuer) {
		t.Fatal("the offline root is not self-signed")
	}
	if err := certificate.CheckSignatureFrom(root); err != nil {
		t.Fatalf("the certificate is not signed by the root: %v", err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(root)
	if _, err := certificate.Verify(x509.VerifyOptions{
		Roots:     roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}); err != nil {
		t.Fatalf("verify the chain: %v", err)
	}

	rootKey, err := keystore.ParseCertificatePEM([]byte(identity.RootPEM))
	if err != nil {
		t.Fatalf("parse the sealed root: %v", err)
	}
	if !bytes.Equal(rootKey.Raw, root.Raw) {
		t.Fatal("the sealed root is not the offline root")
	}
	key, err := identity.PrivateKey()
	if err != nil {
		t.Fatalf("private key: %v", err)
	}
	rootMaterial, err := os.ReadFile(filepath.Join(ceremony.rootDir, "root.key"))
	if err != nil {
		t.Fatalf("read the root key: %v", err)
	}
	offlineRootKey, err := keystore.ParsePrivateKeyPEM(rootMaterial)
	if err != nil {
		t.Fatalf("parse the offline root key: %v", err)
	}
	if key.PublicKey.Equal(&offlineRootKey.PublicKey) {
		t.Fatal("the sealed keystore carries the offline root key")
	}

	shown, stderr, err := execute(t, "ca", "show", "--keystore", ceremony.keystore)
	if err != nil {
		t.Fatalf("ca show: %v\n%s", err, stderr)
	}
	requireNoPrivateKey(t, shown)
	if outputField(t, shown, "dns_name") != ceremonyDNSName {
		t.Fatalf("ca show dns_name = %q", outputField(t, shown, "dns_name"))
	}
	expectedFingerprint := keystore.Fingerprint(certificate)
	if outputField(t, shown, "fingerprint") != expectedFingerprint {
		t.Fatalf("ca show fingerprint = %q, want %q", outputField(t, shown, "fingerprint"), expectedFingerprint)
	}
	if outputField(t, shown, "expires_at") != certificate.NotAfter.UTC().Format(time.RFC3339) {
		t.Fatalf("ca show expires_at = %q", outputField(t, shown, "expires_at"))
	}

	hostKeys := filesCarrying(t, ceremony.hostDir, plaintextKeyMarker)
	if len(hostKeys) != 0 {
		t.Fatalf("the Manager host still carries plaintext private keys: %v", hostKeys)
	}
	offlineKeys := filesCarrying(t, ceremony.rootDir, plaintextKeyMarker)
	if len(offlineKeys) != 1 || filepath.Base(offlineKeys[0]) != "root.key" {
		t.Fatalf("the offline directory carries %v, want only the root key", offlineKeys)
	}
}

func TestCASignDefaultsToATwoYearIntermediate(t *testing.T) {
	ceremony := newCeremony(t)
	ceremony.runRoot(t)
	ceremony.runRequest(t)
	ceremony.runSign(t, ceremony.rootDir)

	certificatePEM, err := os.ReadFile(ceremony.cert)
	if err != nil {
		t.Fatalf("read the certificate: %v", err)
	}
	certificate, err := keystore.ParseCertificatePEM(certificatePEM)
	if err != nil {
		t.Fatalf("parse the certificate: %v", err)
	}

	lifetime := certificate.NotAfter.Sub(certificate.NotBefore)
	if lifetime < 729*24*time.Hour || lifetime > 731*24*time.Hour {
		t.Fatalf("lifetime = %v, want 730 days", lifetime)
	}
}

func TestCAImportTakesTheDNSNameFromTheCertificate(t *testing.T) {
	ceremony := newCeremony(t)
	ceremony.runRoot(t)
	ceremony.runRequest(t)
	ceremony.runSign(t, ceremony.rootDir)

	_, stderr, err := execute(t, "ca", "import",
		"--keystore", ceremony.keystore,
		"--key", ceremony.key,
		"--cert", ceremony.cert,
		"--root", filepath.Join(ceremony.rootDir, "root.crt"))
	if err != nil {
		t.Fatalf("ca import: %v\n%s", err, stderr)
	}

	identity, err := keystore.Open(context.Background(), ceremony.keystore, ceremonyPassphrase)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if identity.DNSName != ceremonyDNSName {
		t.Fatalf("dns name = %q", identity.DNSName)
	}
}

func TestCAImportRefusesACertificateFromAnotherRoot(t *testing.T) {
	first := newCeremony(t)
	first.runRoot(t)
	first.runRequest(t)
	first.runSign(t, first.rootDir)

	otherRoot := filepath.Join(first.root, "other-offline")
	if _, stderr, err := execute(t, "ca", "root", "--out", otherRoot); err != nil {
		t.Fatalf("ca root: %v\n%s", err, stderr)
	}

	_, _, err := first.runImport(t, otherRoot)
	if err == nil {
		t.Fatal("ca import accepted a certificate from another root")
	}
	if !strings.Contains(err.Error(), keystore.ErrChain.Error()) {
		t.Fatalf("err = %v, want the chain refusal", err)
	}
	if !strings.HasPrefix(err.Error(), "keystore: ") {
		t.Fatalf("err = %q, want a named keystore reason", err.Error())
	}
	if _, statErr := os.Stat(first.keystore); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("a refused import wrote a keystore")
	}
	if _, statErr := os.Stat(first.key); statErr != nil {
		t.Fatal("a refused import removed the plaintext private key")
	}
}

func TestCAImportRefusesWithoutAPassphrase(t *testing.T) {
	ceremony := newCeremony(t)
	ceremony.runRoot(t)
	ceremony.runRequest(t)
	ceremony.runSign(t, ceremony.rootDir)
	t.Setenv(config.EnvKeystorePassphrase, "")

	_, _, err := ceremony.runImport(t, ceremony.rootDir)
	if !errors.Is(err, keystore.ErrPassphraseMissing) {
		t.Fatalf("err = %v, want the missing-passphrase refusal", err)
	}
	if _, statErr := os.Stat(ceremony.keystore); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("a refused import wrote a keystore")
	}
}

func TestCACommandsRefuseWithoutTheFilesTheyRead(t *testing.T) {
	ceremony := newCeremony(t)
	ceremony.runRoot(t)
	ceremony.runRequest(t)

	if _, _, err := execute(t, "ca", "sign", "--root", filepath.Join(ceremony.root, "absent"), "--csr", ceremony.csr, "--out", ceremony.cert); err == nil {
		t.Fatal("ca sign accepted an absent root directory")
	}
	if _, _, err := execute(t, "ca", "sign", "--root", ceremony.rootDir, "--csr", filepath.Join(ceremony.root, "absent"), "--out", ceremony.cert); err == nil {
		t.Fatal("ca sign accepted an absent request")
	}
	if _, _, err := execute(t, "ca", "show", "--keystore", ceremony.keystore); !errors.Is(err, keystore.ErrNotFound) {
		t.Fatalf("ca show err = %v, want the missing-keystore refusal", err)
	}
}

func outputField(t *testing.T, output, field string) string {
	t.Helper()

	prefix := field + ": "
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix)
		}
	}
	t.Fatalf("the output carries no %q field:\n%s", field, output)
	return ""
}

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if mode := info.Mode().Perm(); mode != want {
		t.Fatalf("%s mode = %o, want %o", filepath.Base(path), mode, want)
	}
}

func requireNoPrivateKey(t *testing.T, text string) {
	t.Helper()

	if strings.Contains(text, plaintextKeyMarker) {
		t.Fatalf("private key material reached the client output:\n%s", text)
	}
}

func filesCarrying(t *testing.T, directory, marker string) []string {
	t.Helper()

	var carrying []string
	err := filepath.WalkDir(directory, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(source, []byte(marker)) {
			carrying = append(carrying, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", directory, err)
	}
	return carrying
}

func TestCARotateImportsTheNextGeneration(t *testing.T) {
	ceremony := newCeremony(t)
	ceremony.runRoot(t)
	ceremony.runRequest(t)
	ceremony.runSign(t, ceremony.rootDir)
	if _, stderr, err := ceremony.runImport(t, ceremony.rootDir); err != nil {
		t.Fatalf("ca import: %v\n%s", err, stderr)
	}

	second := filepath.Join(ceremony.root, "second")
	if _, stderr, err := execute(t, "ca", "request", "--dir", second, "--dns", ceremonyDNSName); err != nil {
		t.Fatalf("ca request: %v\n%s", err, stderr)
	}
	secondCertificate := filepath.Join(ceremony.root, "second.crt")
	if _, stderr, err := execute(t, "ca", "sign", "--root", ceremony.rootDir, "--csr", filepath.Join(second, "controller.csr"), "--out", secondCertificate); err != nil {
		t.Fatalf("ca sign: %v\n%s", err, stderr)
	}

	rotated, stderr, err := execute(t, "ca", "rotate",
		"--keystore", ceremony.keystore,
		"--key", filepath.Join(second, "controller.key"),
		"--cert", secondCertificate)
	if err != nil {
		t.Fatalf("ca rotate: %v\n%s", err, stderr)
	}
	requireNoPrivateKey(t, rotated)
	if outputField(t, rotated, "generation") != "2" {
		t.Fatalf("ca rotate generation = %q", outputField(t, rotated, "generation"))
	}
	if _, statErr := os.Stat(filepath.Join(second, "controller.key")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("ca rotate left the plaintext intermediate key on the Manager host")
	}

	shown, stderr, err := execute(t, "ca", "show", "--keystore", ceremony.keystore)
	if err != nil {
		t.Fatalf("ca show: %v\n%s", err, stderr)
	}
	requireNoPrivateKey(t, shown)
	generations := outputFields(t, shown, "generation")
	if len(generations) != 2 {
		t.Fatalf("ca show lists %d generations:\n%s", len(generations), shown)
	}
	if !strings.HasPrefix(generations[0], "1 retired ") || !strings.HasPrefix(generations[1], "2 active ") {
		t.Fatalf("ca show generations = %v", generations)
	}

	identity, err := keystore.Open(context.Background(), ceremony.keystore, ceremonyPassphrase)
	if err != nil {
		t.Fatalf("open the rotated keystore: %v", err)
	}
	active, err := identity.ActiveGeneration()
	if err != nil {
		t.Fatalf("active generation: %v", err)
	}
	if active.Generation != 2 {
		t.Fatalf("active generation = %d, want 2", active.Generation)
	}
	if fingerprint := outputField(t, shown, "fingerprint"); fingerprint != mustFingerprint(t, active.CertificatePEM) {
		t.Fatalf("ca show fingerprint = %q, want generation 2", fingerprint)
	}
}

func TestCATrustAdmitsACustomerRootAndRefusesAPublicOne(t *testing.T) {
	ceremony := newCeremony(t)
	ceremony.runRoot(t)
	ceremony.runRequest(t)
	ceremony.runSign(t, ceremony.rootDir)
	if _, stderr, err := ceremony.runImport(t, ceremony.rootDir); err != nil {
		t.Fatalf("ca import: %v\n%s", err, stderr)
	}

	customer := filepath.Join(ceremony.root, "customer")
	if _, stderr, err := execute(t, "ca", "root", "--out", customer); err != nil {
		t.Fatalf("ca root: %v\n%s", err, stderr)
	}
	trusted, stderr, err := execute(t, "ca", "trust", "--keystore", ceremony.keystore, "--root", filepath.Join(customer, "root.crt"))
	if err != nil {
		t.Fatalf("ca trust: %v\n%s", err, stderr)
	}
	requireNoPrivateKey(t, trusted)
	if outputField(t, trusted, "trusted_roots") != "1" {
		t.Fatalf("ca trust trusted_roots = %q", outputField(t, trusted, "trusted_roots"))
	}

	shown, stderr, err := execute(t, "ca", "show", "--keystore", ceremony.keystore)
	if err != nil {
		t.Fatalf("ca show: %v\n%s", err, stderr)
	}
	roots := outputFields(t, shown, "trusted_root")
	if len(roots) != 1 || !strings.HasPrefix(roots[0], outputField(t, trusted, "fingerprint")) {
		t.Fatalf("ca show trusted roots = %v", roots)
	}

	public := filepath.Join(ceremony.root, "public")
	if _, stderr, err := execute(t, "ca", "root", "--out", public); err != nil {
		t.Fatalf("ca root: %v\n%s", err, stderr)
	}
	bundle := filepath.Join(ceremony.root, "public-bundle.pem")
	publicPEM, err := os.ReadFile(filepath.Join(public, "root.crt"))
	if err != nil {
		t.Fatalf("read the public root: %v", err)
	}
	if err := os.WriteFile(bundle, publicPEM, 0o644); err != nil {
		t.Fatalf("write the trust bundle: %v", err)
	}
	t.Setenv(keystore.EnvironmentTrustBundle, bundle)

	_, _, err = execute(t, "ca", "trust", "--keystore", ceremony.keystore, "--root", filepath.Join(public, "root.crt"))
	if !errors.Is(err, keystore.ErrPublicRoot) {
		t.Fatalf("err = %v, want the public-root refusal", err)
	}

	unchanged, stderr, err := execute(t, "ca", "show", "--keystore", ceremony.keystore)
	if err != nil {
		t.Fatalf("ca show after the refusal: %v\n%s", err, stderr)
	}
	if n := len(outputFields(t, unchanged, "trusted_root")); n != 1 {
		t.Fatalf("the refused root left %d trusted roots", n)
	}
}

func outputFields(t *testing.T, output, field string) []string {
	t.Helper()

	var values []string
	prefix := field + ": "
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, prefix) {
			values = append(values, strings.TrimPrefix(line, prefix))
		}
	}
	return values
}

func mustFingerprint(t *testing.T, certificatePEM string) string {
	t.Helper()

	certificate, err := keystore.ParseCertificatePEM([]byte(certificatePEM))
	if err != nil {
		t.Fatalf("parse the generation certificate: %v", err)
	}
	return keystore.Fingerprint(certificate)
}
