package keystore

import (
	"context"
	"fmt"
	"time"
)

func Trust(ctx context.Context, path, passphrase string, rootPEM []byte, options ...Option) (Identity, error) {
	return Admit(ctx, path, passphrase, [][]byte{rootPEM}, options...)
}

func Admit(ctx context.Context, path, passphrase string, rootPEMs [][]byte, options ...Option) (Identity, error) {
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}

	settings := settingsOf(options)
	identity, err := openWith(path, passphrase, settings)
	if err != nil {
		return Identity{}, err
	}

	added := false
	for _, rootPEM := range rootPEMs {
		root, err := ParseCertificatePEM(rootPEM)
		if err != nil {
			return Identity{}, err
		}
		if err := admissibleRoot(root, settings.publicRoots); err != nil {
			return Identity{}, err
		}

		fingerprint := Fingerprint(root)
		if trusted(identity, fingerprint) {
			continue
		}
		identity.TrustedRoots = append(identity.TrustedRoots, string(EncodeCertificatePEM(root)))
		added = true
	}

	if !added {
		return identity, nil
	}
	if err := validate(identity, time.Now().UTC(), "", settings.publicRoots); err != nil {
		return Identity{}, err
	}
	if err := seal(path, passphrase, identity); err != nil {
		return Identity{}, err
	}
	return identity, nil
}

func trusted(identity Identity, fingerprint string) bool {
	for _, source := range identity.TrustedRoots {
		existing, err := ParseCertificatePEM([]byte(source))
		if err == nil && Fingerprint(existing) == fingerprint {
			return true
		}
	}
	return false
}

func Rotate(ctx context.Context, path, passphrase string, keyPEM, certificatePEM []byte, options ...Option) (Identity, Generation, error) {
	if err := ctx.Err(); err != nil {
		return Identity{}, Generation{}, err
	}

	settings := settingsOf(options)
	identity, err := openWith(path, passphrase, settings)
	if err != nil {
		return Identity{}, Generation{}, err
	}

	key, err := ParsePrivateKeyPEM(keyPEM)
	if err != nil {
		return Identity{}, Generation{}, err
	}
	certificate, err := ParseCertificatePEM(certificatePEM)
	if err != nil {
		return Identity{}, Generation{}, err
	}
	if !key.PublicKey.Equal(certificate.PublicKey) {
		return Identity{}, Generation{}, ErrKeyMismatch
	}
	if !IsControllerCA(certificate) {
		return Identity{}, Generation{}, fmt.Errorf("%w: %s", ErrNotCA, certificate.Subject.CommonName)
	}
	root, err := identity.Root()
	if err != nil {
		return Identity{}, Generation{}, err
	}
	if err := certificate.CheckSignatureFrom(root); err != nil {
		return Identity{}, Generation{}, fmt.Errorf("%w: the generation is not signed by the root", ErrChain)
	}
	now := time.Now().UTC()
	if err := withinLifetime(now, certificate); err != nil {
		return Identity{}, Generation{}, err
	}
	if err := certificate.VerifyHostname(identity.DNSName); err != nil {
		return Identity{}, Generation{}, fmt.Errorf("%w: %s", ErrDNSName, identity.DNSName)
	}

	fingerprint := Fingerprint(certificate)
	for _, generation := range identity.Intermediates {
		existing, err := generation.Certificate()
		if err == nil && Fingerprint(existing) == fingerprint {
			return Identity{}, Generation{}, fmt.Errorf("%w: generation %d carries the certificate already", ErrGeneration, generation.Generation)
		}
	}

	rotated := Generation{
		Generation:     identity.NextGeneration(),
		KeyPEM:         string(keyPEM),
		CertificatePEM: string(EncodeCertificatePEM(certificate)),
		Active:         true,
		NotAfter:       certificate.NotAfter.UTC(),
	}
	for index := range identity.Intermediates {
		identity.Intermediates[index].Active = false
	}
	identity.Intermediates = append(identity.Intermediates, rotated)

	if err := validate(identity, now, "", settings.publicRoots); err != nil {
		return Identity{}, Generation{}, err
	}
	if err := seal(path, passphrase, identity); err != nil {
		return Identity{}, Generation{}, err
	}
	return identity, rotated, nil
}
