package recovery

import (
	"context"
	"crypto/x509"
	"fmt"

	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
)

type TrustOptions struct {
	PackagePath        string
	KeystorePath       string
	RecoveryPassphrase string
	KeystorePassphrase string
}

type TrustResult struct {
	DNSName     string
	Fingerprint string
	Anchors     []string
	Admitted    int
}

func RestoreTrust(ctx context.Context, opts TrustOptions) (TrustResult, error) {
	pkg, err := Open(opts.PackagePath, opts.RecoveryPassphrase)
	if err != nil {
		return TrustResult{}, err
	}

	anchors, err := VerifyController(pkg)
	if err != nil {
		return TrustResult{}, err
	}
	result := TrustResult{
		DNSName:     pkg.Controller.DNSName,
		Fingerprint: pkg.Controller.Fingerprint,
		Anchors:     anchorFingerprints(anchors),
	}
	if opts.KeystorePath == "" {
		return result, nil
	}

	identity, err := keystore.Open(ctx, opts.KeystorePath, opts.KeystorePassphrase)
	if err != nil {
		return TrustResult{}, err
	}
	if err := requireCurrentGeneration(identity, pkg); err != nil {
		return TrustResult{}, err
	}

	root, err := identity.Root()
	if err != nil {
		return TrustResult{}, err
	}
	rootFingerprint := keystore.Fingerprint(root)
	admitting := make([][]byte, 0, len(anchors))
	for _, anchor := range anchors {
		if keystore.Fingerprint(anchor) == rootFingerprint {
			continue
		}
		admitting = append(admitting, keystore.EncodeCertificatePEM(anchor))
	}

	before := len(identity.TrustedRoots)
	admitted, err := keystore.Admit(ctx, opts.KeystorePath, opts.KeystorePassphrase, admitting)
	if err != nil {
		return TrustResult{}, err
	}
	result.Admitted = len(admitted.TrustedRoots) - before
	return result, nil
}

func VerifyController(pkg Package) ([]*x509.Certificate, error) {
	chain := make([]*x509.Certificate, 0, len(pkg.Controller.ChainPEM))
	for _, source := range pkg.Controller.ChainPEM {
		certificate, err := keystore.ParseCertificatePEM([]byte(source))
		if err != nil {
			return nil, fmt.Errorf("%w: the package carries a chain entry that is not a PEM certificate", ErrController)
		}
		chain = append(chain, certificate)
	}
	if len(chain) == 0 {
		return nil, fmt.Errorf("%w: the package carries no controller chain", ErrController)
	}

	controller := chain[0]
	if !keystore.IsControllerCA(controller) {
		return nil, fmt.Errorf("%w: %s is not a controller CA certificate", ErrController, controller.Subject.CommonName)
	}
	fingerprint := keystore.Fingerprint(controller)
	if fingerprint != pkg.Controller.Fingerprint {
		return nil, fmt.Errorf("%w: the controller certificate fingerprint is %s, the package records %s",
			ErrController, fingerprint, pkg.Controller.Fingerprint)
	}
	if err := controller.VerifyHostname(pkg.Controller.DNSName); err != nil {
		return nil, fmt.Errorf("%w: the controller certificate does not name %s", ErrController, pkg.Controller.DNSName)
	}
	if len(pkg.TrustAnchors) == 0 {
		return nil, fmt.Errorf("%w: the package carries no trust anchor", ErrTrustAnchor)
	}

	public := keystore.SystemPublicRoots()
	roots := x509.NewCertPool()
	anchors := make([]*x509.Certificate, 0, len(pkg.TrustAnchors))
	for _, source := range pkg.TrustAnchors {
		anchor, err := keystore.ParseCertificatePEM([]byte(source))
		if err != nil {
			return nil, fmt.Errorf("%w: the package carries an anchor that is not a PEM certificate", ErrTrustAnchor)
		}
		if err := anchorCertificate(anchor, public); err != nil {
			return nil, err
		}
		roots.AddCert(anchor)
		anchors = append(anchors, anchor)
	}

	intermediates := x509.NewCertPool()
	for _, certificate := range chain[1:] {
		intermediates.AddCert(certificate)
	}
	if _, err := controller.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: intermediates,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}); err != nil {
		return nil, fmt.Errorf("%w: the controller chain does not lead to a package trust anchor", ErrController)
	}
	return anchors, nil
}

func requireCurrentGeneration(identity keystore.Identity, pkg Package) error {
	active, err := identity.ActiveGeneration()
	if err != nil {
		return err
	}
	current, err := active.Fingerprint()
	if err != nil {
		return err
	}
	if current == pkg.Controller.Fingerprint {
		return nil
	}

	for _, generation := range identity.Generations() {
		fingerprint, err := generation.Fingerprint()
		if err != nil {
			return err
		}
		if fingerprint == pkg.Controller.Fingerprint {
			return fmt.Errorf("%w: the package carries generation %d while the keystore serves generation %d",
				ErrControllerStale, generation.Generation, active.Generation)
		}
	}
	return fmt.Errorf("%w: the package controller fingerprint is %s, the keystore serves %s",
		ErrControllerMatch, pkg.Controller.Fingerprint, current)
}

func anchorCertificate(certificate *x509.Certificate, public *keystore.PublicRoots) error {
	if !certificate.IsCA || !certificate.BasicConstraintsValid || certificate.KeyUsage&x509.KeyUsageCertSign == 0 {
		return fmt.Errorf("%w: %s is not a CA certificate", ErrTrustAnchor, certificate.Subject.CommonName)
	}
	if public.Trusts(certificate) {
		return fmt.Errorf("%w: %s is a public CA certificate", ErrTrustAnchor, certificate.Subject.CommonName)
	}
	return nil
}

func anchorFingerprints(anchors []*x509.Certificate) []string {
	fingerprints := make([]string, 0, len(anchors))
	for _, anchor := range anchors {
		fingerprints = append(fingerprints, keystore.Fingerprint(anchor))
	}
	return fingerprints
}
