package keystore

import (
	"bytes"
	"crypto/x509"
	"fmt"
	"time"
)

func validate(identity Identity, now time.Time, dnsName string) error {
	if identity.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: %d", ErrSchemaVersion, identity.SchemaVersion)
	}

	key, err := identity.PrivateKey()
	if err != nil {
		return err
	}
	certificate, err := identity.Certificate()
	if err != nil {
		return err
	}
	if !key.PublicKey.Equal(certificate.PublicKey) {
		return ErrKeyMismatch
	}
	if !isControllerCA(certificate) {
		return fmt.Errorf("%w: %s", ErrNotCA, certificate.Subject.CommonName)
	}

	chain, err := identity.Chain()
	if err != nil {
		return err
	}
	root, err := identity.Root()
	if err != nil {
		return err
	}
	if !bytes.Equal(root.Raw, chain[len(chain)-1].Raw) {
		return fmt.Errorf("%w: the chain does not end at the configured root", ErrChain)
	}
	if err := isSelfSignedRoot(root); err != nil {
		return err
	}
	if err := ordersToRoot(certificate, chain); err != nil {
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

func ordersToRoot(certificate *x509.Certificate, chain []*x509.Certificate) error {
	child := certificate
	for _, parent := range chain {
		if !parent.IsCA || parent.KeyUsage&x509.KeyUsageCertSign == 0 {
			return fmt.Errorf("%w: %s is not a signing CA", ErrChain, parent.Subject.CommonName)
		}
		if err := child.CheckSignatureFrom(parent); err != nil {
			return fmt.Errorf("%w: %s is not signed by %s", ErrChain, child.Subject.CommonName, parent.Subject.CommonName)
		}
		child = parent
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
