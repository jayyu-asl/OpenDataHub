package keystore

import (
	"bytes"
	"crypto/x509"
	"fmt"
	"time"
)

func validate(identity Identity, now time.Time, dnsName string, public *PublicRoots) error {
	if identity.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: %d", ErrSchemaVersion, identity.SchemaVersion)
	}
	if len(identity.Intermediates) == 0 {
		return fmt.Errorf("%w: the document carries no intermediate generation", ErrGeneration)
	}

	root, err := identity.Root()
	if err != nil {
		return err
	}
	if err := isSelfSignedRoot(root); err != nil {
		return err
	}

	for _, generation := range identity.Intermediates {
		key, err := generation.PrivateKey()
		if err != nil {
			return err
		}
		certificate, err := generation.Certificate()
		if err != nil {
			return err
		}
		if !key.PublicKey.Equal(certificate.PublicKey) {
			return fmt.Errorf("%w: generation %d", ErrKeyMismatch, generation.Generation)
		}
		if !isControllerCA(certificate) {
			return fmt.Errorf("%w: %s", ErrNotCA, certificate.Subject.CommonName)
		}
		if !generation.NotAfter.Equal(certificate.NotAfter.UTC()) {
			return fmt.Errorf("%w: generation %d records %s, the certificate expires at %s", ErrGeneration,
				generation.Generation, generation.NotAfter.UTC().Format(time.RFC3339), certificate.NotAfter.UTC().Format(time.RFC3339))
		}
		if err := certificate.CheckSignatureFrom(root); err != nil {
			return fmt.Errorf("%w: generation %d is not signed by the root", ErrChain, generation.Generation)
		}
	}

	active, err := identity.ActiveGeneration()
	if err != nil {
		return err
	}
	certificate, err := active.Certificate()
	if err != nil {
		return err
	}
	if err := withinLifetime(now, certificate); err != nil {
		return err
	}
	if err := withinLifetime(now, root); err != nil {
		return err
	}

	if identity.DNSName == "" {
		return fmt.Errorf("%w: the identity carries no DNS name", ErrDNSName)
	}
	if err := certificate.VerifyHostname(identity.DNSName); err != nil {
		return fmt.Errorf("%w: %s", ErrDNSName, identity.DNSName)
	}
	if dnsName != "" && dnsName != identity.DNSName {
		return fmt.Errorf("%w: the keystore names %s, the configuration names %s", ErrDNSName, identity.DNSName, dnsName)
	}

	trusted, err := identity.TrustedRootCertificates()
	if err != nil {
		return err
	}
	for _, trustedRoot := range trusted {
		if err := admissibleRoot(trustedRoot, public); err != nil {
			return err
		}
	}
	return nil
}

func admissibleRoot(certificate *x509.Certificate, public *PublicRoots) error {
	if !certificate.IsCA || !certificate.BasicConstraintsValid || certificate.KeyUsage&x509.KeyUsageCertSign == 0 {
		return fmt.Errorf("%w: %s", ErrTrustedRoot, certificate.Subject.CommonName)
	}
	if public.Trusts(certificate) {
		return fmt.Errorf("%w: %s", ErrPublicRoot, certificate.Subject.CommonName)
	}
	return nil
}

func isControllerCA(certificate *x509.Certificate) bool {
	return certificate.IsCA &&
		certificate.BasicConstraintsValid &&
		certificate.KeyUsage&x509.KeyUsageCertSign != 0 &&
		certificate.MaxPathLen == 0 &&
		certificate.MaxPathLenZero
}

func isSelfSignedRoot(certificate *x509.Certificate) error {
	if !certificate.IsCA || !certificate.BasicConstraintsValid {
		return fmt.Errorf("%w: the offline root is not a CA certificate", ErrChain)
	}
	if !bytes.Equal(certificate.RawSubject, certificate.RawIssuer) {
		return fmt.Errorf("%w: the offline root is not self-signed", ErrChain)
	}
	if err := certificate.CheckSignatureFrom(certificate); err != nil {
		return fmt.Errorf("%w: the offline root signature is invalid", ErrChain)
	}
	return nil
}

func withinLifetime(now time.Time, certificate *x509.Certificate) error {
	if now.Before(certificate.NotBefore) {
		return fmt.Errorf("%w: it is not valid before %s", ErrExpired, certificate.NotBefore.UTC().Format(time.RFC3339))
	}
	if now.After(certificate.NotAfter) {
		return fmt.Errorf("%w: it expired at %s", ErrExpired, certificate.NotAfter.UTC().Format(time.RFC3339))
	}
	return nil
}
