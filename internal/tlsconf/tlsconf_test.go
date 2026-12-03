package tlsconf

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCert(t *testing.T, dir, cn string) *x509.CertPool {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	os.WriteFile(filepath.Join(dir, "c.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(filepath.Join(dir, "k.pem"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
	pool := x509.NewCertPool()
	c, _ := x509.ParseCertificate(der)
	pool.AddCert(c)
	return pool
}

func get(url string, cfg *tls.Config) (int, string, error) {
	cl := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 5 * time.Second}
	resp, err := cl.Get(url)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), nil
}

func TestHTTPSOnlyAndReload(t *testing.T) {
	dir := t.TempDir()
	pool1 := writeCert(t, dir, "one")
	r, err := New(filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem"))
	if err != nil {
		t.Fatal(err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{TLSConfig: r.Config(), Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") })}
	go srv.ServeTLS(ln, "", "")
	defer srv.Close()
	addr := ln.Addr().String()

	if code, body, err := get("https://"+addr, &tls.Config{RootCAs: pool1}); err != nil || code != 200 || body != "ok" {
		t.Fatalf("https: %v %d %q", err, code, body)
	}
	if _, _, err := get("https://"+addr, &tls.Config{RootCAs: pool1, MaxVersion: tls.VersionTLS11}); err == nil {
		t.Fatal("TLS 1.1 must be refused")
	}
	if code, _, _ := get("http://"+addr, nil); code != http.StatusBadRequest {
		t.Fatalf("plain http to TLS port: want 400, got %d", code)
	}
	pool2 := writeCert(t, dir, "two")
	if _, _, err := get("https://"+addr, &tls.Config{RootCAs: pool2}); err == nil {
		t.Fatal("new cert must not be served before Reload")
	}
	if err := r.Reload(); err != nil {
		t.Fatal(err)
	}
	if code, _, err := get("https://"+addr, &tls.Config{RootCAs: pool2}); err != nil || code != 200 {
		t.Fatalf("after reload: %v %d", err, code)
	}
}

func TestMissingFilesFail(t *testing.T) {
	if _, err := New("/nope/c.pem", "/nope/k.pem"); err == nil {
		t.Fatal("expected error")
	}
}
