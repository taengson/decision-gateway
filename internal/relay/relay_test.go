package relay_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"decision-gateway/internal/config"
	"decision-gateway/internal/relay"
)

func TestPrivateAccessAndHeaders(t *testing.T) {
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "127.0.0.1" || r.Header.Get("X-Forwarded-Host") != "gateway.test:8443" || r.Header.Get("X-Forwarded-Proto") != "https" {
			t.Errorf("unsafe forwarded headers: %v", r.Header)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	c := load(t, `{"mappings":[{"prefix":"/api","target_url":"`+upstream.URL+`","type":"api"}]}`)
	_, network, _ := net.ParseCIDR("127.0.0.0/8")
	c.Private = &config.Private{Host: "gateway.test:8443", Networks: []*net.IPNet{network}}
	g := relay.New(c)
	for _, tc := range []struct {
		host, remote string
		want         int
	}{
		{"gateway.test:8443", "127.0.0.1:1234", 204},
		{"evil.test:8443", "127.0.0.1:1234", 400},
		{"gateway.test:8443", "192.0.2.1:1234", 403},
		{"gateway.test:8443", "malformed", 403},
	} {
		req := httptest.NewRequest("GET", "https://gateway.test:8443/api", nil)
		req.Host, req.RemoteAddr = tc.host, tc.remote
		req.Header.Set("Forwarded", "for=bad")
		req.Header.Set("X-Forwarded-For", "192.0.2.1")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%s %s: got %d want %d", tc.host, tc.remote, w.Code, tc.want)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls %d", calls.Load())
	}
}

func TestConfigReplacementAndRollback(t *testing.T) {
	server := func(value string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, value) }))
	}
	a, b := server("A"), server("B")
	defer a.Close()
	defer b.Close()
	makeConfig := func(target string) *config.Config {
		return load(t, `{"mappings":[{"prefix":"/api","target_url":"`+target+`","type":"api"}]}`)
	}
	for _, tc := range []struct{ target, want string }{{a.URL, "A"}, {b.URL, "B"}, {a.URL, "A"}} {
		g := relay.New(makeConfig(tc.target))
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", "http://gateway/api", nil))
		if w.Code != 200 || w.Body.String() != tc.want {
			t.Fatalf("got %d %q", w.Code, w.Body.String())
		}
	}
}

func TestPrivateHTTPSAndUntrustedUpstream(t *testing.T) {
	var calls atomic.Int64
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) }))
	defer upstream.Close()
	c := load(t, `{"mappings":[{"prefix":"/api","target_url":"`+upstream.URL+`","type":"api"}]}`)
	_, network, _ := net.ParseCIDR("127.0.0.0/8")
	c.Private = &config.Private{Host: "gateway.test:8443", Networks: []*net.IPNet{network}}
	g := httptest.NewTLSServer(relay.New(c))
	defer g.Close()
	req, err := http.NewRequest("GET", g.URL+"/api", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "gateway.test:8443"
	resp, err := g.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 502 || resp.Header.Get("X-Request-ID") == "" {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if calls.Load() != 0 {
		t.Fatal("untrusted upstream received request")
	}
}

func load(t *testing.T, s string) *config.Config {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSSEStreamingAndCancellation(t *testing.T) {
	const event = "data: first event\n\n"
	type requestInfo struct{ method, path string }
	requests := make(chan requestInfo, 1)
	flushed := make(chan struct{})
	canceled := make(chan struct{})
	exited := make(chan struct{})
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(exited)
		requests <- requestInfo{r.Method, r.URL.Path}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, event); err != nil {
			return
		}
		w.(http.Flusher).Flush()
		close(flushed)
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-release:
		}
	}))
	t.Cleanup(upstream.Close)
	c := load(t, `{"mappings":[{"prefix":"/flash","target_url":"`+upstream.URL+`/v1","type":"api"}]}`)
	g := httptest.NewServer(relay.New(c))
	defer func() {
		close(release)
		g.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.URL+"/flash/chat/completions", strings.NewReader(`{"stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("response: status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	buf := make([]byte, len(event))
	if _, err := io.ReadFull(resp.Body, buf); err != nil {
		t.Fatalf("reading first event: %v", err)
	}
	if string(buf) != event {
		t.Fatalf("first event: %q", buf)
	}
	select {
	case got := <-requests:
		if got != (requestInfo{http.MethodPost, "/v1/chat/completions"}) {
			t.Fatalf("upstream request: %+v", got)
		}
	case <-ctx.Done():
		t.Fatal("upstream request not observed before deadline")
	}
	select {
	case <-flushed:
	case <-ctx.Done():
		t.Fatal("upstream flush not observed before deadline")
	}
	select {
	case <-exited:
		t.Fatal("upstream handler exited before client cancellation")
	default:
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("request ended before client cancellation: %v", err)
	}
	cancel()
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream did not observe client cancellation")
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream handler did not exit")
	}
}

func TestRoutes(t *testing.T) {
	var calls atomic.Int64
	upstream := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			body, _ := io.ReadAll(r.Body)
			w.WriteHeader(201)
			json.NewEncoder(w).Encode([]string{name, r.Method, r.URL.EscapedPath(), r.URL.RawQuery, string(body)})
		}))
	}
	web := upstream("web")
	defer web.Close()
	api := upstream("api")
	defer api.Close()
	c := load(t, `{"mappings":[{"prefix":"/portal","target_url":"`+web.URL+`/"},{"prefix":"/flash","target_url":"`+api.URL+`/v1","type":"api"}]}`)
	g := httptest.NewServer(relay.New(c))
	defer g.Close()
	for _, tc := range []struct{ path, want string }{{"/portal/login?x=1", `["web","POST","/login","x=1","body"]`}, {"/flash/chat/completions?x=1", `["api","POST","/v1/chat/completions","x=1","body"]`}, {"/flash", `["api","POST","/v1","","body"]`}, {"/flash/", `["api","POST","/v1/","","body"]`}, {"/%66lash/a%20b", `["api","POST","/v1/a%20b","","body"]`}} {
		r, err := http.Post(g.URL+tc.path, "text/plain", strings.NewReader("body"))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != 201 || strings.TrimSpace(string(b)) != tc.want {
			t.Errorf("%s: %d %s", tc.path, r.StatusCode, b)
		}
	}
	before := calls.Load()
	for _, path := range []string{"/flash-old/test", "/missing"} {
		r, err := http.Get(g.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 404 {
			t.Errorf("%s: %d", path, r.StatusCode)
		}
	}
	if calls.Load() != before {
		t.Fatal("unregistered path reached upstream")
	}
	w := httptest.NewRecorder()
	relay.New(c).ServeHTTP(w, httptest.NewRequest("GET", "/portal?x=1", nil))
	if w.Code != http.StatusPermanentRedirect || w.Header().Get("Location") != "/portal/?x=1" {
		t.Errorf("web root redirect: %d %q", w.Code, w.Header().Get("Location"))
	}
	for _, path := range []string{"/flash/a%2fb", "/flash/%252f", "/flash/../x", "/flash//x", "/flash/%2e%2e/x"} {
		req := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		relay.New(c).ServeHTTP(w, req)
		if w.Code != 400 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestKnownBodyLimitAndConcurrency(t *testing.T) {
	started := make(chan struct{}, 16)
	release := make(chan struct{})
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		started <- struct{}{}
		<-release
	}))
	defer upstream.Close()
	c := load(t, `{"mappings":[{"prefix":"/api","target_url":"`+upstream.URL+`","type":"api"}]}`)
	g := relay.New(c)
	r := httptest.NewRequest("POST", "/api", strings.NewReader(strings.Repeat("x", (1<<20)+1)))
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != 413 || calls.Load() != 0 {
		t.Fatalf("oversized request: status=%d calls=%d", w.Code, calls.Load())
	}
	for i := 0; i < 16; i++ {
		go g.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api", nil))
	}
	for i := 0; i < 16; i++ {
		<-started
	}
	w = httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("POST", "/api", nil))
	if w.Code != 429 {
		t.Errorf("concurrency limit: %d", w.Code)
	}
	close(release)
}
