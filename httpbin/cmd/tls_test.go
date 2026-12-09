package cmd

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mccutchen/go-httpbin/v2/internal/testing/assert"
)

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// generateTestCert returns a PEM-encoded self-signed certificate and private
// key with the given common name.
func generateTestCert(t *testing.T, commonName string) (certPEM, keyPEM []byte) {
	t.Helper()

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	assert.NilError(t, err)
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	assert.NilError(t, err)

	template := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	assert.NilError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(priv)
	assert.NilError(t, err)

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	assert.NilError(t, os.WriteFile(path, data, 0o600))
}

// writeKeyPair generates a new certificate with the given common name and
// writes it and its key to certFile and keyFile.
func writeKeyPair(t *testing.T, certFile, keyFile, commonName string) {
	t.Helper()
	certPEM, keyPEM := generateTestCert(t, commonName)
	writeFile(t, certFile, certPEM)
	writeFile(t, keyFile, keyPEM)
}

// keyPairPaths returns cert and key file paths in a new temp dir.
func keyPairPaths(t *testing.T) (certFile, keyFile string) {
	dir := t.TempDir()
	return filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
}

func commonName(t *testing.T, cert *tls.Certificate) string {
	t.Helper()
	x509Cert, err := x509.ParseCertificate(cert.Certificate[0])
	assert.NilError(t, err)
	return x509Cert.Subject.CommonName
}

func assertServes(t *testing.T, r *certReloader, wantCN string) {
	t.Helper()
	cert, err := r.GetCertificate(nil)
	assert.NilError(t, err)
	assert.Equal(t, commonName(t, cert), wantCN, "unexpected certificate")
}

func TestCertReloader_InitialLoad(t *testing.T) {
	t.Parallel()

	certFile, keyFile := keyPairPaths(t)
	writeKeyPair(t, certFile, keyFile, "initial")
	dir := filepath.Dir(certFile)

	reloader, err := newCertReloader(certFile, keyFile, discardLogger)
	assert.NilError(t, err)
	assertServes(t, reloader, "initial")

	corruptFile := filepath.Join(dir, "corrupt.crt")
	writeFile(t, corruptFile, []byte("bad-pem-data"))
	_, otherKeyPEM := generateTestCert(t, "other")
	mismatchedKeyFile := filepath.Join(dir, "mismatched.key")
	writeFile(t, mismatchedKeyFile, otherKeyPEM)

	errorCases := map[string]struct{ certFile, keyFile string }{
		"missing cert":   {filepath.Join(dir, "missing.crt"), keyFile},
		"missing key":    {certFile, filepath.Join(dir, "missing.key")},
		"corrupt cert":   {corruptFile, keyFile},
		"mismatched key": {certFile, mismatchedKeyFile},
	}
	for name, tc := range errorCases {
		t.Run(name, func(t *testing.T) {
			if _, err := newCertReloader(tc.certFile, tc.keyFile, discardLogger); err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

func TestCertReloader_ReloadAndFallback(t *testing.T) {
	t.Parallel()

	certFile, keyFile := keyPairPaths(t)
	writeKeyPair(t, certFile, keyFile, "v1")

	reloader, err := newCertReloader(certFile, keyFile, discardLogger)
	assert.NilError(t, err)
	assertServes(t, reloader, "v1")

	writeKeyPair(t, certFile, keyFile, "v2")
	assertServes(t, reloader, "v2")

	// A corrupt cert file keeps the last good certificate in service
	writeFile(t, certFile, []byte("invalid-certificate-bytes"))
	assertServes(t, reloader, "v2")

	// A missing key file keeps the last good certificate in service
	assert.NilError(t, os.Remove(keyFile))
	assertServes(t, reloader, "v2")

	// Recovery picks up the new certificate
	writeKeyPair(t, certFile, keyFile, "v3")
	assertServes(t, reloader, "v3")
}

func TestCertReloader_Symlinks(t *testing.T) {
	t.Parallel()

	// Mimic the layout Kubernetes uses for mounted secrets:
	//   server.crt -> data/server.crt, data -> v1
	// and rotate by atomically repointing data -> v2.
	dir := t.TempDir()
	for _, version := range []string{"v1", "v2"} {
		versionDir := filepath.Join(dir, version)
		assert.NilError(t, os.Mkdir(versionDir, 0o755))
		writeKeyPair(t, filepath.Join(versionDir, "server.crt"), filepath.Join(versionDir, "server.key"), version)
	}

	dataLink := filepath.Join(dir, "data")
	assert.NilError(t, os.Symlink(filepath.Join(dir, "v1"), dataLink))
	certFile, keyFile := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	assert.NilError(t, os.Symlink(filepath.Join(dataLink, "server.crt"), certFile))
	assert.NilError(t, os.Symlink(filepath.Join(dataLink, "server.key"), keyFile))

	reloader, err := newCertReloader(certFile, keyFile, discardLogger)
	assert.NilError(t, err)
	assertServes(t, reloader, "v1")

	tmpLink := filepath.Join(dir, "data_tmp")
	assert.NilError(t, os.Symlink(filepath.Join(dir, "v2"), tmpLink))
	assert.NilError(t, os.Rename(tmpLink, dataLink))
	assertServes(t, reloader, "v2")
}

func TestCertReloader_Concurrency(t *testing.T) {
	t.Parallel()

	certFile, keyFile := keyPairPaths(t)
	writeKeyPair(t, certFile, keyFile, "concurrent-0")

	reloader, err := newCertReloader(certFile, keyFile, discardLogger)
	assert.NilError(t, err)

	done := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
					if cert, err := reloader.GetCertificate(nil); err != nil || cert == nil {
						t.Errorf("GetCertificate() = %v, %v", cert, err)
						return
					}
				}
			}
		})
	}
	for i := 1; i <= 5; i++ {
		writeKeyPair(t, certFile, keyFile, fmt.Sprintf("concurrent-%d", i))
	}
	close(done)
	wg.Wait()

	assertServes(t, reloader, "concurrent-5")
}

func TestCertReloader_LiveHTTPS(t *testing.T) {
	t.Parallel()

	certFile, keyFile := keyPairPaths(t)
	writeKeyPair(t, certFile, keyFile, "live-1")

	reloader, err := newCertReloader(certFile, keyFile, discardLogger)
	assert.NilError(t, err)

	// Serve the same way listenAndServeGracefully does. (httptest's StartTLS
	// would inject its own certificate, bypassing GetCertificate.)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	assert.NilError(t, err)
	srv := &http.Server{
		Handler:   http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
		TLSConfig: &tls.Config{GetCertificate: reloader.GetCertificate},
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	defer srv.Close()
	url := "https://" + ln.Addr().String()

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed test certs
			DisableKeepAlives: true,
		},
	}
	assertPeerCN := func(want string) {
		t.Helper()
		resp, err := client.Get(url)
		assert.NilError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, resp.TLS.PeerCertificates[0].Subject.CommonName, want, "unexpected peer certificate")
	}

	assertPeerCN("live-1")
	writeKeyPair(t, certFile, keyFile, "live-2")
	assertPeerCN("live-2")
}
