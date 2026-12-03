package app_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	identityDNSName    = "controller.example.test"
	identityPassphrase = "a passphrase only the operator holds"
)

func identityFixture(t *testing.T, dnsName string) keystore.Identity {
	t.Helper()

	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	return keystoretest.Identity(t, intermediate, root, dnsName)
}

func sealIdentity(t *testing.T, path, passphrase string, identity keystore.Identity) string {
	t.Helper()

	keystoretest.Seal(t, path, passphrase, identity)
	return path
}

func identityConfigBody(t *testing.T, fixture hostFixture, dsn, listen, keystorePath, dnsName string) string {
	t.Helper()

	return fmt.Sprintf("listen: %q\nstate_dir: %q\ndatabase:\n  dsn: %q\nhost_contract:\n  path: %q\nkeystore:\n  path: %q\ncontroller:\n  dns_name: %q\nagent:\n  listen: %q\n",
		listen, fixture.stateDir, dsn, fixture.manifestPath, keystorePath, dnsName, freeAddress(t))
}

func TestRunRefusesUnusableKeystoreMaterial(t *testing.T) {
	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, identityDNSName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	valid := keystoretest.Identity(t, intermediate, root, identityDNSName)

	mismatched := keystoretest.IdentityWithGenerations(t, root, identityDNSName,
		keystoretest.Generation(t, keystoretest.Intermediate(t, root, identityDNSName, now.Add(-time.Hour), now.AddDate(2, 0, 0)), 1, true))
	mismatched.Intermediates[0].KeyPEM = string(keystoretest.KeyPEM(t, keystoretest.Key(t)))
	leaf := keystoretest.Leaf(t, root, identityDNSName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	expiredIntermediate := keystoretest.Intermediate(t, root, identityDNSName, now.AddDate(0, 0, -30), now.Add(-time.Minute))

	cases := []struct {
		name       string
		write      func(t *testing.T, path string)
		passphrase string
		dnsName    string
		expect     error
	}{
		{
			name:       "no keystore file",
			passphrase: identityPassphrase,
			dnsName:    identityDNSName,
			write:      func(t *testing.T, path string) {},
			expect:     keystore.ErrNotFound,
		},
		{
			name:       "no passphrase",
			write:      sealWith(valid, identityPassphrase),
			passphrase: "",
			dnsName:    identityDNSName,
			expect:     keystore.ErrPassphraseMissing,
		},
		{
			name:       "wrong passphrase",
			write:      sealWith(valid, identityPassphrase),
			passphrase: "another passphrase entirely",
			dnsName:    identityDNSName,
			expect:     keystore.ErrPassphrase,
		},
		{
			name:       "corrupt payload",
			passphrase: identityPassphrase,
			dnsName:    identityDNSName,
			write: func(t *testing.T, path string) {
				if err := os.WriteFile(path, []byte("not an age payload\n"), 0o600); err != nil {
					t.Fatalf("write the payload: %v", err)
				}
			},
			expect: keystore.ErrCorrupt,
		},
		{
			name:       "private key does not match the certificate",
			write:      sealWith(mismatched, identityPassphrase),
			passphrase: identityPassphrase,
			dnsName:    identityDNSName,
			expect:     keystore.ErrKeyMismatch,
		},
		{
			name:       "certificate is not a CA",
			write:      sealWith(keystoretest.Identity(t, leaf, root, identityDNSName), identityPassphrase),
			passphrase: identityPassphrase,
			dnsName:    identityDNSName,
			expect:     keystore.ErrNotCA,
		},
		{
			name:       "certificate is expired",
			write:      sealWith(keystoretest.Identity(t, expiredIntermediate, root, identityDNSName), identityPassphrase),
			passphrase: identityPassphrase,
			dnsName:    identityDNSName,
			expect:     keystore.ErrExpired,
		},
		{
			name:       "configuration names another controller",
			write:      sealWith(valid, identityPassphrase),
			passphrase: identityPassphrase,
			dnsName:    "another.example.test",
			expect:     keystore.ErrDNSName,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newHostFixture(t)
			t.Setenv(config.EnvKeystorePassphrase, tc.passphrase)
			path := filepath.Join(t.TempDir(), "controller.age")
			if tc.write != nil {
				tc.write(t, path)
			}

			address := freeAddress(t)
			configPath := writeConfig(t, identityConfigBody(t, fixture, "postgres://odh:odh@127.0.0.1:1/odh?sslmode=disable", address, path, tc.dnsName))

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			err := app.Run(ctx, app.Options{ConfigPath: configPath})
			if err == nil {
				t.Fatal("the manager started on unusable keystore material")
			}
			var refusal app.Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want a refusal", err)
			}
			if !strings.HasPrefix(refusal.Reason, tc.expect.Error()) {
				t.Fatalf("reason = %q, want it to start with %q", refusal.Reason, tc.expect.Error())
			}
			if !strings.HasPrefix(refusal.Reason, "keystore: ") {
				t.Fatalf("reason = %q, want the keystore: prefix", refusal.Reason)
			}
			if tc.passphrase != "" && strings.Contains(refusal.Reason, tc.passphrase) {
				t.Fatalf("reason = %q, it carries the passphrase", refusal.Reason)
			}

			connection, dialErr := net.DialTimeout("tcp", address, 500*time.Millisecond)
			if dialErr == nil {
				_ = connection.Close()
				t.Fatal("the manager bound a socket after refusing the keystore")
			}
		})
	}
}

func TestRunReusesTheStoredIdentityAcrossRestarts(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		t.Setenv(config.EnvKeystorePassphrase, identityPassphrase)
		directory := filepath.Join(fixture.root, "keystore")
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		path := sealIdentity(t, filepath.Join(directory, "controller.age"), identityPassphrase, identityFixture(t, identityDNSName))

		stored, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read the keystore: %v", err)
		}
		first, err := keystore.Open(context.Background(), path, identityPassphrase)
		if err != nil {
			t.Fatalf("open the keystore: %v", err)
		}
		firstFingerprint, err := first.Fingerprint()
		if err != nil {
			t.Fatalf("fingerprint: %v", err)
		}

		configPath := writeConfig(t, identityConfigBody(t, fixture, database.DSN, freeAddress(t), path, identityDNSName))

		running := startManager(t, configPath)
		waitForHealth(t, running)
		if err := running.stop(t); err != nil {
			t.Fatalf("run: %v", err)
		}

		second := startManager(t, writeConfig(t, identityConfigBody(t, fixture, database.DSN, freeAddress(t), path, identityDNSName)))
		waitForHealth(t, second)
		if err := second.stop(t); err != nil {
			t.Fatalf("run again: %v", err)
		}

		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read the keystore after the restart: %v", err)
		}
		if !bytes.Equal(stored, after) {
			t.Fatal("the restart rewrote the stored identity")
		}

		reopened, err := keystore.Open(context.Background(), path, identityPassphrase)
		if err != nil {
			t.Fatalf("reopen the keystore: %v", err)
		}
		secondFingerprint, err := reopened.Fingerprint()
		if err != nil {
			t.Fatalf("fingerprint: %v", err)
		}
		if secondFingerprint != firstFingerprint {
			t.Fatalf("fingerprint = %s, want the stored %s", secondFingerprint, firstFingerprint)
		}

		entries, err := os.ReadDir(directory)
		if err != nil {
			t.Fatalf("read the keystore directory: %v", err)
		}
		if len(entries) != 1 || entries[0].Name() != "controller.age" {
			t.Fatalf("the keystore directory carries %d entries, want only the keystore", len(entries))
		}
	})
}

func TestRunKeepsKeyMaterialOutOfLogsAuditAndResponses(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		t.Setenv(config.EnvKeystorePassphrase, identityPassphrase)
		identity := identityFixture(t, identityDNSName)
		path := sealIdentity(t, filepath.Join(t.TempDir(), "controller.age"), identityPassphrase, identity)

		var logged bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
		t.Cleanup(func() { slog.SetDefault(previous) })

		configPath := writeConfig(t, identityConfigBody(t, fixture, database.DSN, freeAddress(t), path, identityDNSName))
		running := startManager(t, configPath)
		waitForHealth(t, running)

		var responses []string
		for _, route := range []string{"/healthz", "/readyz", "/api/v1/version"} {
			status, body := get(t, running.address+route)
			if status == 0 {
				t.Fatalf("%s is unreachable: %s", route, body)
			}
			responses = append(responses, body)
		}
		if err := running.stop(t); err != nil {
			t.Fatalf("run: %v", err)
		}

		identityLog := logged.String()
		if !strings.Contains(identityLog, "manager identity loaded") {
			t.Fatalf("the manager did not report the loaded identity:\n%s", identityLog)
		}
		fingerprint, err := identity.Fingerprint()
		if err != nil {
			t.Fatalf("fingerprint: %v", err)
		}
		if !strings.Contains(identityLog, fingerprint) {
			t.Fatalf("the manager did not report the identity fingerprint:\n%s", identityLog)
		}

		auditDetail := appendIdentityEvent(t, database, fingerprint)
		if !strings.Contains(auditDetail, fingerprint) {
			t.Fatalf("the audit detail does not carry the public fingerprint: %q", auditDetail)
		}

		for _, secret := range keyMaterial(t, identity) {
			for name, text := range map[string]string{
				"log":      identityLog,
				"audit":    auditDetail,
				"response": strings.Join(responses, "\n"),
			} {
				if strings.Contains(text, secret) {
					t.Fatalf("%s carries key material: %q", name, secret)
				}
			}
		}
	})
}

func sealWith(identity keystore.Identity, passphrase string) func(t *testing.T, path string) {
	return func(t *testing.T, path string) {
		t.Helper()
		sealIdentity(t, path, passphrase, identity)
	}
}

func appendIdentityEvent(t *testing.T, database storetest.Database, fingerprint string) string {
	t.Helper()

	db := database.Open(t)
	event := audit.Event{
		Actor:      "system",
		Effective:  "system",
		Scope:      "manager",
		Action:     "controller_identity_loaded",
		ObjectType: "controller_identity",
		ObjectID:   identityDNSName,
		Detail:     map[string]any{"dns_name": identityDNSName, "fingerprint": fingerprint},
	}
	if err := audit.Critical(context.Background(), db, event, func(context.Context, *sql.Tx) error { return nil }); err != nil {
		t.Fatalf("append the audit event: %v", err)
	}

	var detail string
	if err := db.SQL().QueryRowContext(context.Background(), "SELECT detail FROM management_audit ORDER BY audit_id DESC LIMIT 1").Scan(&detail); err != nil {
		t.Fatalf("read the audit detail: %v", err)
	}
	return detail
}

func keyMaterial(t *testing.T, identity keystore.Identity) []string {
	t.Helper()

	keyPEM := identity.Intermediates[0].KeyPEM
	block, _ := pem.Decode([]byte(keyPEM))
	if block == nil {
		t.Fatal("the fixture private key is not PEM")
	}
	encoded := base64.StdEncoding.EncodeToString(block.Bytes)

	return []string{identityPassphrase, "PRIVATE KEY", keyPEM, encoded[:48], encoded[len(encoded)-48:]}
}

func TestRunRefusesAPublicRootInTheTrustSet(t *testing.T) {
	fixture := newHostFixture(t)
	t.Setenv(config.EnvKeystorePassphrase, identityPassphrase)

	now := time.Now().UTC()
	public := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	identity := identityFixture(t, identityDNSName)
	identity.TrustedRoots = []string{string(keystoretest.CertificatePEM(public.Certificate))}
	path := sealIdentity(t, filepath.Join(t.TempDir(), "controller.age"), identityPassphrase, identity)

	bundle := filepath.Join(t.TempDir(), "public-roots.pem")
	if err := os.WriteFile(bundle, keystoretest.CertificatePEM(public.Certificate), 0o644); err != nil {
		t.Fatalf("write the trust bundle: %v", err)
	}
	t.Setenv(keystore.EnvironmentTrustBundle, bundle)

	address := freeAddress(t)
	configPath := writeConfig(t, identityConfigBody(t, fixture, "postgres://odh:odh@127.0.0.1:1/odh?sslmode=disable", address, path, identityDNSName))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err := app.Run(ctx, app.Options{ConfigPath: configPath})
	if err == nil {
		t.Fatal("the manager started with a public CA as a management trust anchor")
	}
	var refusal app.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if !strings.HasPrefix(refusal.Reason, keystore.ErrPublicRoot.Error()) {
		t.Fatalf("reason = %q, want the public-root refusal", refusal.Reason)
	}
	if connection, dialErr := net.DialTimeout("tcp", address, 500*time.Millisecond); dialErr == nil {
		_ = connection.Close()
		t.Fatal("the manager bound a socket after refusing the trust set")
	}
}
