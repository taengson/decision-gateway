package desktop

import (
	"crypto/rand"
	"crypto/x509"
	gatewayconfig "decision-gateway/internal/config"
	"encoding/json"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestServiceHTTPSPrepareReuseAndValidation(t *testing.T) {
	dir := t.TempDir()
	manager := &Manager{dir: dir}
	c := Config{Listen: "192.168.1.10:4040", LANHTTP: true, Mappings: []Mapping{{Prefix: "/web/groupware", TargetURL: "https://gw.example.com", LANWebPort: 4043, Type: "web"}}}
	cert, err := manager.PrepareServiceHTTPS(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	again, err := manager.PrepareServiceHTTPS(c, 0)
	if err != nil || again.CertFile != cert.CertFile {
		t.Fatalf("not reused: %v", err)
	}
	data, err := os.ReadFile(cert.CAFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(data)
	leaf, err := x509.ParseCertificate(cert.Certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "192.168.1.10"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(cert.KeyFile)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("key permissions: %v", err)
	}
	if err = cert.Validate("192.168.1.11"); err == nil {
		t.Fatal("wrong IP accepted")
	}
	c.Mappings[0].HTTPS = cert
	if issues := MappingIssues(c); len(issues) != 0 {
		t.Fatal(issues)
	}
	raw, err := encode(c)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = gatewayconfig.LoadStructure(path); err != nil {
		t.Fatal(err)
	}
	// Changing IP while retaining the old certificate must fail, not silently replace it.
	c.Listen = "192.168.1.11:4040"
	if _, err = manager.PrepareServiceHTTPS(c, 0); err == nil {
		t.Fatal("stale certificate accepted")
	}
	// A newly prepared configuration can generate a certificate for the new IP.
	c.Mappings[0].HTTPS = nil
	next, err := manager.PrepareServiceHTTPS(c, 0)
	if err != nil || next.CertFile == cert.CertFile {
		t.Fatalf("new IP: %v", err)
	}
	c.Mappings[0].HTTPS = next
	c.Mappings[0].LANWebPort = 0
	if len(MappingIssues(c)) == 0 {
		t.Fatal("HTTPS without port accepted")
	}
}

func TestServiceHTTPSRejectsInvalidCertificates(t *testing.T) {
	cert, err := generateServiceTLS(t.TempDir(), net.ParseIP("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := generateServiceTLS(t.TempDir(), net.ParseIP("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	wrong := *cert
	wrong.KeyFile = other.KeyFile
	if wrong.Validate("127.0.0.1") == nil {
		t.Fatal("mismatched key accepted")
	}
	// An expired leaf is rejected before the listener starts.
	b, _ := os.ReadFile(cert.CertFile)
	block, _ := pem.Decode(b)
	leaf, _ := x509.ParseCertificate(block.Bytes)
	if !leaf.NotAfter.After(time.Now()) {
		t.Fatal("new certificate expired")
	}
	keyPEM, _ := os.ReadFile(cert.KeyFile)
	keyBlock, _ := pem.Decode(keyPEM)
	key, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	expired := *leaf
	expired.NotBefore = time.Now().Add(-48 * time.Hour)
	expired.NotAfter = time.Now().Add(-24 * time.Hour)
	expiredDER, err := x509.CreateCertificate(rand.Reader, &expired, &expired, leaf.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	expiredPath := filepath.Join(t.TempDir(), "expired.pem")
	if err = os.WriteFile(expiredPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: expiredDER}), 0600); err != nil {
		t.Fatal(err)
	}
	stale := *cert
	stale.CertFile = expiredPath
	if stale.Validate("127.0.0.1") == nil {
		t.Fatal("expired certificate accepted")
	}
	c := Config{Listen: "127.0.0.1:4040", LANHTTP: true, Mappings: []Mapping{{Prefix: "/web", TargetURL: "http://127.0.0.1:1", LANWebPort: 4041, HTTPS: cert}}}
	b, _ = json.Marshal(c)
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, b, 0600)
	if _, err = gatewayconfig.LoadStructure(path); err != nil {
		t.Fatal(err)
	}
	c.Mappings[0].HTTPS.CertFile = "missing"
	b, _ = json.Marshal(c)
	os.WriteFile(path, b, 0600)
	if _, err = gatewayconfig.LoadStructure(path); err == nil {
		t.Fatal("missing certificate accepted")
	}
}
