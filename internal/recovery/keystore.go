package recovery

import (
	"context"
	"fmt"

	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
)

type KeystoreOptions struct {
	PackagePath        string
	OutPath            string
	RecoveryPassphrase string
	KeystorePassphrase string
}

type KeystoreResult struct {
	Path        string
	DNSName     string
	Fingerprint string
}

func RestoreKeystore(ctx context.Context, opts KeystoreOptions) (KeystoreResult, error) {
	pkg, err := Open(opts.PackagePath, opts.RecoveryPassphrase)
	if err != nil {
		return KeystoreResult{}, err
	}
	if _, err := VerifyController(pkg); err != nil {
		return KeystoreResult{}, err
	}
	if len(pkg.Keystore.Sealed) == 0 {
		return KeystoreResult{}, fmt.Errorf("%w: the package carries no sealed keystore", ErrKeystoreMatch)
	}

	identity, err := keystore.OpenSealed(ctx, pkg.Keystore.Sealed, opts.KeystorePassphrase)
	if err != nil {
		return KeystoreResult{}, fmt.Errorf("%w: %v", ErrKeystoreSealed, err)
	}
	fingerprint, err := identity.Fingerprint()
	if err != nil {
		return KeystoreResult{}, err
	}
	if fingerprint != pkg.Controller.Fingerprint {
		return KeystoreResult{}, fmt.Errorf("%w: the sealed keystore serves %s, the package controller is %s",
			ErrKeystoreMatch, fingerprint, pkg.Controller.Fingerprint)
	}
	path := opts.OutPath
	if path == "" {
		path = pkg.Keystore.Path
	}
	if path == "" {
		return KeystoreResult{}, ErrKeystorePath
	}
	if err := writeAtomically(path, pkg.Keystore.Sealed); err != nil {
		return KeystoreResult{}, err
	}

	return KeystoreResult{Path: path, DNSName: identity.DNSName, Fingerprint: fingerprint}, nil
}
