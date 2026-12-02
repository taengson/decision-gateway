package relay

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"decision-gateway/internal/config"
)

func TestWebOriginTranslation(t *testing.T) {
	target, _ := url.Parse("https://upstream.example/base")
	for _, tc := range []struct {
		name, origin, referer, wantOrigin, wantRef string
		https                                      bool
	}{
		{name: "prefix", origin: "http://gateway.test:4048", referer: "http://gateway.test:4048/web/mybee/VO00?q=1#fragment", wantOrigin: "https://upstream.example", wantRef: "https://upstream.example/base/VO00?q=1"},
		{name: "escaped path", origin: "http://gateway.test:4048", referer: "http://gateway.test:4048/web/mybee/a%20b", wantOrigin: "https://upstream.example", wantRef: "https://upstream.example/base/a%20b"},
		{name: "HTTPS browser", https: true, origin: "https://gateway.test:4048", referer: "https://gateway.test:4048/web/mybee/VO00", wantOrigin: "https://upstream.example", wantRef: "https://upstream.example/base/VO00"},
		{name: "external", origin: "https://external.example", referer: "https://external.example/login", wantOrigin: "https://external.example", wantRef: "https://external.example/login"},
		{name: "opaque", origin: "null", referer: "http://gateway.test:4048/web/mybee/VO00", wantOrigin: "null", wantRef: "http://gateway.test:4048/web/mybee/VO00"},
		{name: "other port", origin: "http://gateway.test:4049", wantOrigin: "http://gateway.test:4049"},
		{name: "other scheme", origin: "https://gateway.test:4048", wantOrigin: "https://gateway.test:4048"},
		{name: "origin path invalid", origin: "http://gateway.test:4048/path", wantOrigin: "http://gateway.test:4048/path"},
		{name: "missing origin", referer: "http://gateway.test:4048/web/mybee/VO00", wantRef: "https://upstream.example/base/VO00"},
		{name: "other mapping referrer", origin: "http://gateway.test:4048", referer: "http://gateway.test:4048/web/mail/", wantOrigin: "https://upstream.example", wantRef: "http://gateway.test:4048/web/mail/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "http://gateway.test:4048/web/mybee/api/auth/login", strings.NewReader(`{}`))
			if tc.https {
				req.TLS = &tls.ConnectionState{}
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			out := req.Clone(req.Context())
			out.Header = req.Header.Clone()
			rewriteWebRequestOrigin(req, out, target, "/web/mybee")
			if out.Header.Get("Origin") != tc.wantOrigin || out.Referer() != tc.wantRef {
				t.Fatalf("got origin=%q referer=%q", out.Header.Get("Origin"), out.Referer())
			}
			if req.Header.Get("Origin") != tc.origin || req.Referer() != tc.referer {
				t.Fatal("incoming headers mutated")
			}
		})
	}
	req := httptest.NewRequest("POST", "http://gateway.test:4048/", nil)
	req.Header.Add("Origin", "http://gateway.test:4048")
	req.Header.Add("Origin", "https://external.example")
	out := req.Clone(req.Context())
	out.Header = req.Header.Clone()
	rewriteWebRequestOrigin(req, out, target, "")
	if len(out.Header.Values("Origin")) != 2 {
		t.Fatal("multiple origins trusted")
	}
}

// Local-only regression for a backend that compares Origin with its own Host.
func TestWebLoginOriginCompatibility(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			if r.Header.Get("Origin") != "http://"+r.Host {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(403)
				io.WriteString(w, `{"error":true,"message":"origin mismatch"}`)
				return
			}
			if r.Referer() != "http://"+r.Host+"/VO00" {
				http.Error(w, "referrer mismatch", 403)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "local_session", Value: "ok", Path: "/", HttpOnly: true})
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"user":{"id":"local-test"}}`)
			return
		}
		if _, err := r.Cookie("local_session"); err != nil {
			http.Error(w, "no session", 401)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer backend.Close()
	target, _ := url.Parse(backend.URL)
	for _, enabled := range []bool{false, true} {
		gateway := httptest.NewServer(New(&config.Config{Mappings: []config.Mapping{{Prefix: "/web/mybee", ID: "mybee", Type: "web", WebRoot: true, Target: target, RewriteOrigin: enabled}}}))
		jar, _ := cookiejar.New(nil)
		client := gateway.Client()
		client.Jar = jar
		req, _ := http.NewRequest("POST", gateway.URL+"/api/auth/login", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", gateway.URL)
		req.Header.Set("Referer", gateway.URL+"/VO00")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if !enabled && resp.StatusCode != 403 {
			t.Fatal("missing reproduction")
		}
		if enabled {
			if resp.StatusCode != 200 {
				t.Fatalf("login status %d", resp.StatusCode)
			}
			resp, err = client.Get(gateway.URL + "/home")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatal("session not preserved")
			}
			req, _ = http.NewRequest("POST", gateway.URL+"/api/auth/login", strings.NewReader(`{}`))
			req.Header.Set("Origin", "https://external.example")
			resp, err = client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != 403 {
				t.Fatal("external origin accepted")
			}
		}
		client.CloseIdleConnections()
		gateway.Close()
	}
}
