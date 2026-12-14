package relay

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"decision-gateway/internal/config"
)

func TestTrustedUpstreamTLS(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	gateway := New(&config.Config{Mappings: []config.Mapping{{Prefix: "/api", ID: "api", Type: "api", Target: target}}})
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	gateway.apiTransport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	w := httptest.NewRecorder()
	gateway.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://gateway/api", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d", w.Code)
	}
}

func TestAPIKeyInjection(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected auth or cookie")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"mappings":[{"prefix":"/api","target_url":%q,"type":"api","api_key_vault_ref":"0123456789abcdef0123456789abcdef"}]}`, upstream.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.LoadWithSecrets(path, map[string]string{"0123456789abcdef0123456789abcdef": "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	g := New(c)
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	g.apiTransport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	r := httptest.NewRequest("GET", "http://gateway/api", nil)
	r.Header.Set("Authorization", "Bearer attacker")
	r.Header.Set("Cookie", "secret=x")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "test-key") || strings.Contains(logs.String(), "test-key") {
		t.Fatal("secret leaked to response or logs")
	}
}
