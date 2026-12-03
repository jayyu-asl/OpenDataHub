package keystore

import (
	"crypto/x509"
	"os"
)

const EnvironmentTrustBundle = "SSL_CERT_FILE"

type PublicRoots struct {
	pool *x509.CertPool
}

func NewPublicRoots(pool *x509.CertPool) *PublicRoots {
	if pool == nil {
		pool = x509.NewCertPool()
	}
	return &PublicRoots{pool: pool}
}

func SystemPublicRoots() *PublicRoots {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if path := os.Getenv(EnvironmentTrustBundle); path != "" {
		if source, readErr := os.ReadFile(path); readErr == nil {
			pool.AppendCertsFromPEM(source)
		}
	}
	return &PublicRoots{pool: pool}
}

func (p *PublicRoots) Trusts(certificate *x509.Certificate) bool {
	if p == nil || p.pool == nil || certificate == nil {
		return false
	}
	_, err := certificate.Verify(x509.VerifyOptions{
		Roots:     p.pool,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	return err == nil
}
