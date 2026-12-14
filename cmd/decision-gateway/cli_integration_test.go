package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// This exercises the built CLI, including its system trust store and startup path.
func TestCLIPrivateDeployment(t *testing.T) {
	dir := t.TempDir()
	binName := "gateway"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	bin := filepath.Join(dir, binName)
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	certFiles := func(name string, expired bool) (string, string, *x509.Certificate) {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		end := now.Add(time.Hour)
		if expired {
			end = now.Add(-time.Minute)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: end, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
		der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		keyDER, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return write(name+".crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), write(name+".key", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})), parsed
	}
	cert, key, leaf := certFiles("valid", false)
	_, otherKey, _ := certFiles("other", false)
	expiredCert, expiredKey, _ := certFiles("expired", true)
	var webCalls, aCalls, bCalls atomic.Int64
	// Darwin uses the system keychain rather than SSL_CERT_FILE for verification.
	// Keep the process/routing coverage there without altering the system trust store.
	trustedUpstream := runtime.GOOS != "darwin" && runtime.GOOS != "windows"
	if !trustedUpstream {
		t.Run("trusted HTTPS upstream and API key", func(t *testing.T) {
			t.Skip("platform system verifier does not honor SSL_CERT_FILE")
		})
	}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webCalls.Add(1)
		fmt.Fprintf(w, "web:%s", r.URL.Path)
	}))
	t.Cleanup(web.Close)
	api := func(name, secret string, calls *atomic.Int64) *httptest.Server {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			wantAuth := ""
			if trustedUpstream {
				wantAuth = "Bearer " + secret
			}
			if r.Header.Get("Authorization") != wantAuth || r.Header.Get("Cookie") != "" {
				w.WriteHeader(401)
				return
			}
			fmt.Fprintf(w, "%s:%s:auth-ok", name, r.URL.Path)
		})
		var s *httptest.Server
		if trustedUpstream {
			s = httptest.NewTLSServer(handler)
		} else {
			s = httptest.NewServer(handler)
		}
		t.Cleanup(s.Close)
		return s
	}
	a := api("A", "test-secret-A", &aCalls)
	b := api("B", "test-secret-B", &bCalls)
	// httptest TLS servers use the same test CA certificate.
	caFile := ""
	if trustedUpstream {
		caFile = write("upstream-ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.Certificate().Raw}))
	}
	write("api-a.key", []byte("test-secret-A\n"))
	write("api-b.key", []byte("test-secret-B\n"))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	origin := "https://" + address
	config := func(name, target, apiKey, certPath, keyPath, cidr string) string {
		t.Helper()
		if !trustedUpstream {
			apiKey = ""
		}
		value := map[string]any{"listen": address, "private": map[string]any{"public_origin": origin, "cert_file": certPath, "key_file": keyPath, "client_cidrs": []string{cidr}}, "mappings": []any{map[string]any{"prefix": "/web", "target_url": web.URL + "/site", "type": "web"}, map[string]any{"prefix": "/api", "target_url": target + "/v1", "type": "api", "api_key_file": apiKey}}}
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return write(name+".json", data)
	}
	configA := config("a", a.URL, "api-a.key", cert, key, "127.0.0.0/8")
	configB := config("b", b.URL, "api-b.key", cert, key, "127.0.0.0/8")
	blocked := config("blocked", a.URL, "api-a.key", cert, key, "192.0.2.0/24")
	bad := map[string]string{
		"missing certificate":   config("missing-cert", a.URL, "api-a.key", filepath.Join(dir, "missing"), key, "127.0.0.0/8"),
		"missing key":           config("missing-key", a.URL, "api-a.key", cert, filepath.Join(dir, "missing"), "127.0.0.0/8"),
		"mismatched key":        config("mismatch", a.URL, "api-a.key", cert, otherKey, "127.0.0.0/8"),
		"expired certificate":   config("expired-config", a.URL, "api-a.key", expiredCert, expiredKey, "127.0.0.0/8"),
		"invalid configuration": write("invalid.json", []byte(`{"listen":"`+address+`","mappings":[]}`)),
	}
	validData, err := os.ReadFile(configA)
	if err != nil {
		t.Fatal(err)
	}
	bad["certificate hostname mismatch"] = write("wrong-host.json", bytes.Replace(validData, []byte(origin), []byte("https://wrong.example:443"), 1))
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	transport := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: time.Second}
	env := append(os.Environ(), "SSL_CERT_FILE="+caFile, "SSL_CERT_DIR="+dir)
	check := func(path string, valid bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "-config", path, "-check")
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if ctx.Err() != nil || (err == nil) != valid {
			t.Fatalf("check %s: %v: %s", path, err, out)
		}
	}
	assertClosed := func() {
		t.Helper()
		conn, err := net.DialTimeout("tcp", address, 200*time.Millisecond)
		if err == nil {
			conn.Close()
			t.Fatal("listener unexpectedly open")
		}
	}
	type process struct {
		cmd     *exec.Cmd
		done    chan error
		logs    bytes.Buffer
		stopped bool
	}
	start := func(path string) *process {
		t.Helper()
		p := &process{cmd: exec.Command(bin, "-config", path), done: make(chan error, 1)}
		p.cmd.Env, p.cmd.Stdout, p.cmd.Stderr = env, &p.logs, &p.logs
		if err := p.cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { p.done <- p.cmd.Wait() }()
		t.Cleanup(func() {
			if !p.stopped {
				_ = p.cmd.Process.Kill()
				<-p.done
				p.stopped = true
			}
		})
		return p
	}
	stop := func(p *process) string {
		t.Helper()
		if runtime.GOOS == "windows" {
			// Graceful shutdown is signal-based and Unix-only; Windows requires Kill.
			_ = p.cmd.Process.Kill()
			<-p.done
			p.stopped = true
			assertClosed()
			return p.logs.String()
		}
		if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-p.done:
			p.stopped = true
			if err != nil {
				t.Fatalf("gateway stop: %v: %s", err, p.logs.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("gateway stop timed out")
		}
		assertClosed()
		return p.logs.String()
	}
	request := func(path, host string) (int, string) {
		t.Helper()
		req, err := http.NewRequest("GET", origin+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			req.Host = host
		}
		req.Header.Set("Authorization", "Bearer client-secret")
		req.Header.Set("Cookie", "client-cookie=secret")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Header.Get("X-Request-ID") == "" {
			t.Fatal("missing request ID")
		}
		for _, secret := range []string{"test-secret-A", "test-secret-B", "client-secret", "client-cookie", a.URL, b.URL, web.URL} {
			if strings.Contains(fmt.Sprint(resp.Header), secret) {
				t.Fatalf("response headers leak %q", secret)
			}
		}
		return resp.StatusCode, string(body)
	}
	ready := func(p *process) {
		t.Helper()
		deadline := time.NewTimer(8 * time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			resp, err := client.Get(origin + "/not-mapped")
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode == 404 || resp.StatusCode == 403 {
					return
				}
				t.Fatalf("unexpected readiness status %d", resp.StatusCode)
			}
			select {
			case err := <-p.done:
				p.stopped = true
				t.Fatalf("gateway exited: %v: %s", err, p.logs.String())
			case <-deadline.C:
				t.Fatal("gateway readiness timed out")
			case <-ticker.C:
			}
		}
	}
	assertResponse := func(path, host string, status int, body string) {
		t.Helper()
		got, text := request(path, host)
		if got != status || text != body {
			t.Fatalf("%s: got %d %q, want %d %q", path, got, text, status, body)
		}
		for _, secret := range []string{"test-secret-A", "test-secret-B", "client-secret", "client-cookie", a.URL, b.URL, web.URL} {
			if strings.Contains(text, secret) {
				t.Fatalf("response leaks %q", secret)
			}
		}
	}
	check(configA, true)
	p := start(configA)
	ready(p)
	assertResponse("/web/page", "", 200, "web:/site/page")
	assertResponse("/api/chat", "", 200, "A:/v1/chat:auth-ok")
	beforeWeb, beforeA, beforeB := webCalls.Load(), aCalls.Load(), bCalls.Load()
	assertResponse("/api/chat", "wrong.example:443", 400, "bad request\n")
	if webCalls.Load() != beforeWeb || aCalls.Load() != beforeA || bCalls.Load() != beforeB {
		t.Fatal("Host rejection reached upstream")
	}
	for _, path := range bad {
		check(path, false)
	}
	assertResponse("/api/chat", "", 200, "A:/v1/chat:auth-ok") // failed preflight did not interrupt A
	logs := stop(p)
	for name, path := range bad {
		t.Run(name, func(t *testing.T) {
			check(path, false)
			assertClosed()
			p := start(path)
			select {
			case err := <-p.done:
				p.stopped = true
				if err == nil {
					t.Fatal("invalid startup succeeded")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("invalid startup did not exit")
			}
			assertClosed()
		})
	}
	// Restore the previous combination after a failed replacement startup.
	check(configA, true)
	p = start(configA)
	ready(p)
	assertResponse("/web/page", "", 200, "web:/site/page")
	assertResponse("/api/chat", "", 200, "A:/v1/chat:auth-ok")
	logs += stop(p)
	check(configB, true)
	p = start(configB)
	ready(p)
	assertResponse("/api/chat", "", 200, "B:/v1/chat:auth-ok")
	logs += stop(p)
	check(blocked, true)
	p = start(blocked)
	ready(p)
	beforeWeb, beforeA, beforeB = webCalls.Load(), aCalls.Load(), bCalls.Load()
	assertResponse("/web/page", "", 403, "forbidden\n")
	assertResponse("/api/chat", "", 403, "forbidden\n")
	if webCalls.Load() != beforeWeb || aCalls.Load() != beforeA || bCalls.Load() != beforeB {
		t.Fatal("CIDR rejection reached upstream")
	}
	logs += stop(p)
	// A valid configuration with an unavailable upstream represents relay failure.
	deadListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadURL := "https://" + deadListener.Addr().String()
	deadListener.Close()
	failed := config("unavailable", deadURL, "api-b.key", cert, key, "127.0.0.0/8")
	check(failed, true)
	p = start(failed)
	ready(p)
	assertResponse("/api/chat", "", 502, "Bad Gateway\n")
	logs += stop(p)
	check(configA, true)
	p = start(configA)
	ready(p)
	assertResponse("/web/page", "", 200, "web:/site/page")
	assertResponse("/api/chat", "", 200, "A:/v1/chat:auth-ok")
	logs += stop(p)
	for _, secret := range []string{"test-secret-A", "test-secret-B", "client-secret", "client-cookie", a.URL, b.URL, web.URL, a.Listener.Addr().String(), b.Listener.Addr().String(), web.Listener.Addr().String(), deadURL, deadListener.Addr().String()} {
		if strings.Contains(logs, secret) {
			t.Errorf("application log leaks %q", secret)
		}
	}
}
