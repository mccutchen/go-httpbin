package cmd

import (
	"bytes"
	"crypto/tls"
	"log/slog"
	"os"
	"sync"
)

// certReloader serves a TLS certificate loaded from disk, reloading it when
// the contents of the certificate or key file change. If a reload fails (e.g.
// because a file is mid-write), the previously loaded certificate continues
// to be served.
//
// Note: the primary use case here is a k8s + cert-manager deployment. See
// this comment for the integration test that was used to verify the
// implementation, in case we need to revisit it:
// https://github.com/mccutchen/go-httpbin/pull/277#issuecomment-8241328248
type certReloader struct {
	certFile string
	keyFile  string
	logger   *slog.Logger

	mu      sync.Mutex
	cert    *tls.Certificate
	certPEM []byte
	keyPEM  []byte
}

// newCertReloader returns a certReloader after successfully loading the
// initial certificate and key.
func newCertReloader(certFile, keyFile string, logger *slog.Logger) (*certReloader, error) {
	r := &certReloader{certFile: certFile, keyFile: keyFile, logger: logger}
	if err := r.loadIfChanged(); err != nil {
		return nil, err
	}
	return r, nil
}

// GetCertificate implements tls.Config.GetCertificate.
func (r *certReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.loadIfChanged(); err != nil {
		r.logger.Warn("failed to reload TLS certificate, using cached certificate", "err", err)
	}
	return r.cert, nil
}

// loadIfChanged loads the certificate and key into r.cert if nothing has been
// loaded yet or if the contents of either file have changed since the last
// successful load. On error, r.cert is left untouched. Callers must hold
// r.mu, except during construction.
func (r *certReloader) loadIfChanged() error {
	certPEM, err := os.ReadFile(r.certFile)
	if err != nil {
		return err
	}
	keyPEM, err := os.ReadFile(r.keyFile)
	if err != nil {
		return err
	}
	if r.cert != nil && bytes.Equal(certPEM, r.certPEM) && bytes.Equal(keyPEM, r.keyPEM) {
		return nil
	}

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	r.cert, r.certPEM, r.keyPEM = &cert, certPEM, keyPEM

	r.logger.Info("loaded TLS certificate", "cert_file", r.certFile, "key_file", r.keyFile)
	return nil
}
