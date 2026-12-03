// Package tlsconf builds the server's TLS configuration. The service speaks
// HTTPS only; certificate and key are loaded from files and can be reloaded
// without a restart (SIGHUP) so renewals do not interrupt clients.
package tlsconf

import (
	"crypto/tls"
	"sync/atomic"
)

type Reloader struct {
	certFile, keyFile string
	cur               atomic.Pointer[tls.Certificate]
}

// New loads the certificate once; it fails if the files are missing or invalid.
func New(certFile, keyFile string) (*Reloader, error) {
	r := &Reloader{certFile: certFile, keyFile: keyFile}
	if err := r.Reload(); err != nil {
		return nil, err
	}
	return r, nil
}

// Reload re-reads the files. On error the previously loaded certificate stays in use.
func (r *Reloader) Reload() error {
	c, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return err
	}
	r.cur.Store(&c)
	return nil
}

// Config returns a TLS 1.2+ server configuration that serves the current certificate.
func (r *Reloader) Config() *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return r.cur.Load(), nil },
	}
}
