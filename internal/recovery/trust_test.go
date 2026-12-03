package recovery_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/recovery"
)

func TestRestoreKeystoreWritesTheSealedDocumentAtomically(t *testing.T) {
	w := newWorld(t)
	path := w.sealedPackage(t, w.packageOf(t))
	out := filepath.Join(t.TempDir(), "restored.age")

	result, err := recovery.RestoreKeystore(context.Background(), recovery.KeystoreOptions{
		PackagePath:        path,
		OutPath:            out,
		RecoveryPassphrase: recoveryPassphrase,
		KeystorePassphrase: keystorePassphrase,
	})
	if err != nil {
		t.Fatalf("restore the keystore: %v", err)
	}
	if result.Path != out || result.DNSName != controllerDNSName || result.Fingerprint != w.fingerprint(t) {
		t.Fatalf("restore result = %+v", result)
	}

	info, err := os.Stat(out)
	if err != nil {
		t.Fatalf("stat the restored keystore: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("restored keystore mode = %o, want 0600", info.Mode().Perm())
	}
	restored, err := keystore.Open(context.Background(), out, keystorePassphrase)
	if err != nil {
		t.Fatalf("open the restored keystore: %v", err)
	}
	if restored.DNSName != controllerDNSName {
		t.Fatalf("restored keystore names %s, want %s", restored.DNSName, controllerDNSName)
	}
}

func TestRestoreKeystoreFallsBackToTheRecordedPath(t *testing.T) {
	w := newWorld(t)
	out := filepath.Join(t.TempDir(), "recorded.age")
	pkg := w.packageOf(t)
	pkg.Keystore.Path = out
	path := w.sealedPackage(t, pkg)

	if _, err := recovery.RestoreKeystore(context.Background(), recovery.KeystoreOptions{
		PackagePath:        path,
		RecoveryPassphrase: recoveryPassphrase,
		KeystorePassphrase: keystorePassphrase,
	}); err != nil {
		t.Fatalf("restore the keystore: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("the recorded keystore path was not written: %v", err)
	}
}

func TestRestoreKeystoreRefusesMaterialItCannotTrust(t *testing.T) {
	w := newWorld(t)
	other := newWorld(t)

	truncated := w.packageOf(t)
	truncated.Keystore.Sealed = truncated.Keystore.Sealed[:len(truncated.Keystore.Sealed)/2]

	foreign := w.packageOf(t)
	foreign.Controller = other.packageOf(t).Controller
	foreign.TrustAnchors = other.packageOf(t).TrustAnchors

	unsealed := w.packageOf(t)
	unsealed.Keystore.Sealed = nil

	cases := []struct {
		name     string
		pkg      recovery.Package
		keystore string
		want     error
	}{
		{name: "wrong keystore passphrase", pkg: w.packageOf(t), keystore: "another keystore passphrase", want: recovery.ErrKeystoreSealed},
		{name: "truncated sealed keystore", pkg: truncated, keystore: keystorePassphrase, want: recovery.ErrKeystoreSealed},
		{name: "mismatched controller", pkg: foreign, keystore: keystorePassphrase, want: recovery.ErrKeystoreMatch},
		{name: "absent sealed keystore", pkg: unsealed, keystore: keystorePassphrase, want: recovery.ErrKeystoreMatch},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			path := w.sealedPackage(t, testCase.pkg)
			out := filepath.Join(t.TempDir(), "restored.age")

			_, err := recovery.RestoreKeystore(context.Background(), recovery.KeystoreOptions{
				PackagePath:        path,
				OutPath:            out,
				RecoveryPassphrase: recoveryPassphrase,
				KeystorePassphrase: testCase.keystore,
			})
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
			if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a refused restore wrote %s", out)
			}
		})
	}
}

func TestRestoreTrustAdmitsThePackageAnchorsIntoTheKeystore(t *testing.T) {
	w := newWorld(t)
	customer := customerRoot(t)
	pkg := w.packageOf(t)
	pkg.TrustAnchors = append(pkg.TrustAnchors, string(keystoretest.CertificatePEM(customer.Certificate)))
	path := w.sealedPackage(t, pkg)

	result, err := recovery.RestoreTrust(context.Background(), recovery.TrustOptions{
		PackagePath:        path,
		KeystorePath:       w.path,
		RecoveryPassphrase: recoveryPassphrase,
		KeystorePassphrase: keystorePassphrase,
	})
	if err != nil {
		t.Fatalf("restore the trust: %v", err)
	}
	if result.Admitted != 1 || len(result.Anchors) != 2 {
		t.Fatalf("trust result = %+v, want one anchor admitted of two", result)
	}
	if result.DNSName != controllerDNSName || result.Fingerprint != w.fingerprint(t) {
		t.Fatalf("trust result = %+v, want the package controller", result)
	}

	identity, err := keystore.Open(context.Background(), w.path, keystorePassphrase)
	if err != nil {
		t.Fatalf("open the keystore: %v", err)
	}
	trusted, err := identity.TrustedRootCertificates()
	if err != nil {
		t.Fatalf("read the trusted roots: %v", err)
	}
	if len(trusted) != 1 || keystore.Fingerprint(trusted[0]) != keystore.Fingerprint(customer.Certificate) {
		t.Fatalf("trusted roots = %d, want the customer root once", len(trusted))
	}

	again, err := recovery.RestoreTrust(context.Background(), recovery.TrustOptions{
		PackagePath:        path,
		KeystorePath:       w.path,
		RecoveryPassphrase: recoveryPassphrase,
		KeystorePassphrase: keystorePassphrase,
	})
	if err != nil {
		t.Fatalf("restore the trust again: %v", err)
	}
	if again.Admitted != 0 {
		t.Fatalf("second admit = %d, want the anchor to be present already", again.Admitted)
	}
}

func TestRestoreTrustValidatesWithoutAKeystore(t *testing.T) {
	w := newWorld(t)
	path := w.sealedPackage(t, w.packageOf(t))

	result, err := recovery.RestoreTrust(context.Background(), recovery.TrustOptions{
		PackagePath:        path,
		RecoveryPassphrase: recoveryPassphrase,
	})
	if err != nil {
		t.Fatalf("validate the trust: %v", err)
	}
	if result.Admitted != 0 || len(result.Anchors) != 1 {
		t.Fatalf("trust result = %+v, want the package anchor without an admission", result)
	}
}

func TestRestoreTrustRefusesAStaleControllerChain(t *testing.T) {
	now := nowUTC()
	root := keystoretest.Root(t, now.Add(-hour), now.AddDate(10, 0, 0))
	first := keystoretest.Intermediate(t, root, controllerDNSName, now.Add(-hour), now.AddDate(2, 0, 0))
	second := keystoretest.Intermediate(t, root, controllerDNSName, now.Add(-hour), now.AddDate(2, 0, 0))
	identity := keystoretest.IdentityWithGenerations(t, root, controllerDNSName,
		keystoretest.Generation(t, first, 1, false),
		keystoretest.Generation(t, second, 2, true))

	path := filepath.Join(t.TempDir(), "controller.age")
	keystoretest.Seal(t, path, keystorePassphrase, identity)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the keystore: %v", err)
	}

	stale := recovery.Package{
		SchemaVersion: recovery.SchemaVersion,
		CreatedAt:     now,
		Controller: recovery.Controller{
			DNSName:     controllerDNSName,
			Fingerprint: keystore.Fingerprint(first.Certificate),
			ChainPEM: []string{
				string(keystoretest.CertificatePEM(first.Certificate)),
				string(keystoretest.CertificatePEM(root.Certificate)),
			},
		},
		TrustAnchors: []string{string(keystoretest.CertificatePEM(root.Certificate))},
		Operations:   recovery.Operations{GeneratedAt: now},
	}
	w := &world{dir: filepath.Dir(path), identity: identity, path: path}
	packagePath := w.sealedPackage(t, stale)

	_, err = recovery.RestoreTrust(context.Background(), recovery.TrustOptions{
		PackagePath:        packagePath,
		KeystorePath:       path,
		RecoveryPassphrase: recoveryPassphrase,
		KeystorePassphrase: keystorePassphrase,
	})
	if !errors.Is(err, recovery.ErrControllerStale) {
		t.Fatalf("stale chain error = %v, want ErrControllerStale", err)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the keystore again: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("a refused trust restore rewrote the keystore")
	}
}

func TestRestoreTrustRefusesAMismatchedOrUnusableControllerChain(t *testing.T) {
	w := newWorld(t)
	other := newWorld(t)

	mismatched := w.packageOf(t)
	mismatched.Controller = other.packageOf(t).Controller
	mismatched.TrustAnchors = other.packageOf(t).TrustAnchors

	noChain := w.packageOf(t)
	noChain.Controller.ChainPEM = nil

	leafAnchor := w.packageOf(t)
	leafAnchor.TrustAnchors = []string{string(keystoretest.CertificatePEM(keystoretest.Leaf(t, w.root, controllerDNSName, nowUTC().Add(-hour), nowUTC().AddDate(1, 0, 0)).Certificate))}

	noAnchor := w.packageOf(t)
	noAnchor.TrustAnchors = nil

	foreignAnchor := w.packageOf(t)
	foreignAnchor.TrustAnchors = []string{string(keystoretest.CertificatePEM(customerRoot(t).Certificate))}

	cases := []struct {
		name string
		pkg  recovery.Package
		want error
	}{
		{name: "mismatched controller", pkg: mismatched, want: recovery.ErrControllerMatch},
		{name: "no controller chain", pkg: noChain, want: recovery.ErrController},
		{name: "no trust anchor", pkg: noAnchor, want: recovery.ErrTrustAnchor},
		{name: "leaf as trust anchor", pkg: leafAnchor, want: recovery.ErrTrustAnchor},
		{name: "anchor that signed nothing", pkg: foreignAnchor, want: recovery.ErrController},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			path := w.sealedPackage(t, testCase.pkg)
			_, err := recovery.RestoreTrust(context.Background(), recovery.TrustOptions{
				PackagePath:        path,
				KeystorePath:       w.path,
				RecoveryPassphrase: recoveryPassphrase,
				KeystorePassphrase: keystorePassphrase,
			})
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestRestoreTrustRefusesAMissingKeystore(t *testing.T) {
	w := newWorld(t)
	path := w.sealedPackage(t, w.packageOf(t))

	_, err := recovery.RestoreTrust(context.Background(), recovery.TrustOptions{
		PackagePath:        path,
		KeystorePath:       filepath.Join(t.TempDir(), "absent.age"),
		RecoveryPassphrase: recoveryPassphrase,
		KeystorePassphrase: keystorePassphrase,
	})
	if !errors.Is(err, keystore.ErrNotFound) {
		t.Fatalf("missing keystore error = %v, want keystore.ErrNotFound", err)
	}
}
