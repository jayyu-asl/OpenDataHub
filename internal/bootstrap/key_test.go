package bootstrap_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/bootstrap"
)

func keyFile(t *testing.T, mode os.FileMode, passphrase string) string {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the principal key: %v", err)
	}

	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(private, "odh-manager")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(private, "odh-manager", []byte(passphrase))
	}
	if err != nil {
		t.Fatalf("marshal the principal key: %v", err)
	}

	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), mode); err != nil {
		t.Fatalf("write the principal key: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("set the key mode: %v", err)
	}
	return path
}

func TestAPrivateKeyOnlyAReachableFileAdmitsIsLoaded(t *testing.T) {
	signer, refusal := bootstrap.LoadSigner(keyFile(t, 0o600, ""))
	if refusal != nil {
		t.Fatalf("a private key with mode 0600 was refused: %s", refusal.Reason)
	}
	if signer.PublicKey() == nil {
		t.Fatal("the loaded signer carries no public key")
	}
}

func TestAKeyFileAnotherAccountCouldReadIsRefused(t *testing.T) {
	for _, mode := range []os.FileMode{0o640, 0o644, 0o604, 0o660} {
		_, refusal := bootstrap.LoadSigner(keyFile(t, mode, ""))
		if refusal == nil || refusal.Reason != bootstrap.ReasonKeyPermissions {
			t.Fatalf("mode %04o was admitted: %+v", mode, refusal)
		}
	}
}

func TestAnEncryptedKeyWithNoUnlockPathIsRefused(t *testing.T) {
	_, refusal := bootstrap.LoadSigner(keyFile(t, 0o600, "a passphrase"))
	if refusal == nil || refusal.Reason != bootstrap.ReasonKeyEncrypted {
		t.Fatalf("an encrypted key was admitted: %+v", refusal)
	}
}

func TestAnUnusableKeyIsRefusedWithANamedReasonAndCarriesNoKeyMaterial(t *testing.T) {
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, []byte("not a private key"), 0o600); err != nil {
		t.Fatalf("write the unusable key: %v", err)
	}

	_, refusal := bootstrap.LoadSigner(path)
	if refusal == nil || refusal.Reason != bootstrap.ReasonKeyInvalid {
		t.Fatalf("an unusable key was admitted: %+v", refusal)
	}
	if strings.Contains(refusal.Error(), "not a private key") {
		t.Fatalf("the refusal carries the key material: %s", refusal.Error())
	}

	_, missing := bootstrap.LoadSigner(filepath.Join(t.TempDir(), "absent"))
	if missing == nil || missing.Reason != bootstrap.ReasonKeyMissing {
		t.Fatalf("a missing key was admitted: %+v", missing)
	}
	if strings.Contains(missing.Error(), "absent") {
		t.Fatalf("the refusal carries the key path: %s", missing.Error())
	}
}
