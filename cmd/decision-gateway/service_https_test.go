package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"decision-gateway/internal/config"
	"decision-gateway/internal/relay"
)

func TestMixedServiceHTTPSMaintainsSecureSession(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" && r.Method == "POST" {
			if r.Header.Get("X-Forwarded-Proto") != "https" {
				t.Error("HTTPS forwarding scheme lost")
			}
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "test-session", Path: "/", Secure: true, HttpOnly: true})
			http.Redirect(w, r, "/home", http.StatusSeeOther)
			return
		}
		if r.URL.Path == "/home" {
			if c, e := r.Cookie("JSESSIONID"); e != nil || c.Value != "test-session" {
				http.Error(w, "no session", 401)
				return
			}
		}
		io.WriteString(w, "session ok")
	}))
	defer backend.Close()
	target, _ := url.Parse(backend.URL)
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	cert := fixture.TLS.Certificates[0]
	listeners := make([]net.Listener, 3)
	for i := range listeners {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		listeners[i] = l
		defer l.Close()
	}
	port := func(i int) int { return listeners[i].Addr().(*net.TCPAddr).Port }
	c := &config.Config{Listen: listeners[0].Addr().String(), LANHTTP: true, Mappings: []config.Mapping{
		{Prefix: "/web/groupware", ID: "gw", Type: "web", Target: target, LANWebPort: port(1), PublicHost: "groupware.localhost", HTTPS: &config.ServiceTLS{Certificate: &cert}},
		{Prefix: "/web/mail", ID: "mail", Type: "web", Target: target, LANWebPort: port(2)},
	}}
	secureAddr := listeners[1].Addr().String()
	listeners[1] = serviceTLSListener(listeners[1], c.Mappings[0].HTTPS)
	server := &http.Server{Handler: relay.New(c)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveListeners(ctx, server, listeners, false) }()
	defer func() {
		cancel()
		if e := <-done; e != nil {
			t.Error(e)
		}
	}()
	roots := x509.NewCertPool()
	leaf, _ := x509.ParseCertificate(cert.Certificate[0])
	roots.AddCert(leaf)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Timeout: 3 * time.Second, Jar: jar, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	defer client.CloseIdleConnections()
	resp, e := client.PostForm("https://"+secureAddr+"/login", url.Values{"id": {"test"}})
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "session ok" || resp.Request.URL.Path != "/home" {
		t.Fatalf("login failed: %d %s", resp.StatusCode, b)
	}
	resp, e = client.Get("https://" + secureAddr + "/home")
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal("session lost on refresh")
	}
	resp, e = client.Get("http://" + listeners[2].Addr().String() + "/asset")
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal("HTTP service stopped working")
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e = client.Get("http://" + c.Listen + "/web/groupware/home?x=1")
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Location"); got != "https://"+secureAddr+"/home?x=1" {
		t.Fatalf("wrong redirect: %s", got)
	}
	req, _ := http.NewRequest("GET", "http://"+c.Listen+"/home", nil)
	req.Host = "groupware.localhost"
	resp, e = client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Location"), "https://"+secureAddr) {
		t.Fatal("host entry bypasses HTTPS")
	}
	resp, e = client.Post("http://"+c.Listen+"/web/groupware/login", "application/x-www-form-urlencoded", strings.NewReader("id=test"))
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatal("HTTP POST was forwarded to HTTPS service")
	}
	req, _ = http.NewRequest("GET", "https://"+secureAddr+"/home", nil)
	req.Host = "unexpected.example:" + strconv.Itoa(port(1))
	resp, e = client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 421 {
		t.Fatal("unexpected HTTPS Host accepted")
	}
}
