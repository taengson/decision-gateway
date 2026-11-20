package relay

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"decision-gateway/internal/config"
)

func TestWebLogin(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/base/login":
			w.Header().Add("Set-Cookie", "session=ok; Path=/base; HttpOnly; SameSite=Lax")
			w.Header().Add("Set-Cookie", "old=; Path=/base; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT")
			w.Header().Set("Location", "/base/home?next=1")
			w.WriteHeader(302)
		case "/base/home", "/base/css/app.css", "/base/api/me":
			c, err := r.Cookie("session")
			if err != nil || c.Value != "ok" {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, "ok")
		default:
			w.WriteHeader(404)
		}
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL + "/base")
	g := httptest.NewServer(New(&config.Config{Mappings: []config.Mapping{{Prefix: "/portal", ID: "web", Type: "web", Target: u}}}))
	defer g.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	resp, err := client.Post(g.URL+"/portal/login", "text/plain", strings.NewReader("login"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Request.URL.Path != "/portal/home" || resp.Request.URL.RawQuery != "next=1" {
		t.Fatalf("redirect: %v", resp.Status)
	}
	for _, path := range []string{"/portal/css/app.css", "/portal/api/me"} {
		resp, err = client.Get(g.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
	}
}

func TestWebRewriteGuards(t *testing.T) {
	target, _ := url.Parse("https://127.0.0.1:8443/base")
	m := &config.Mapping{Prefix: "/portal", Target: target}
	requestURL, _ := url.Parse("https://127.0.0.1:8443/base/login")
	for _, tc := range []struct {
		location, want string
		fail           bool
	}{
		{"home?x=1#part", "/portal/home?x=1#part", false},
		{"https://127.0.0.1:8443/base/home", "/portal/home", false},
		{"https://evil.test/base", "", true},
		{"/base-old/home", "", true},
		{"/base/%2e%2e/x", "", true},
	} {
		r := &http.Response{Header: http.Header{"Location": []string{tc.location}}, Request: &http.Request{URL: requestURL}}
		err := rewriteWebResponse(r, m, nil)
		if (err != nil) != tc.fail || (!tc.fail && r.Header.Get("Location") != tc.want) {
			t.Errorf("%q: %q %v", tc.location, r.Header.Get("Location"), err)
		}
	}
	for _, tc := range []struct {
		raw, want string
		ok        bool
	}{
		{"sid=x; Domain=internal; Path=/base; Secure; HttpOnly; SameSite=Lax", "sid=x; Secure; HttpOnly; SameSite=Lax; Path=/portal", true},
		{"sid=; Path=/; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT", "sid=; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Path=/portal", true},
		{"__Host-id=x; Secure; Path=/", "", false}, {"sid=x; Path=/other", "", false}, {"sid=x; Path=/base; Path=/", "", false},
	} {
		got, ok := rewriteCookie(tc.raw, "/base/login", m)
		if got != tc.want || ok != tc.ok {
			t.Errorf("cookie %q: %q %v", tc.raw, got, ok)
		}
	}
	root, _ := url.Parse("https://127.0.0.1:8443/")
	got, ok := rewriteCookie("sid=x; Path=/admin", "/login", &config.Mapping{Prefix: "/portal", Target: root})
	if !ok || got != "sid=x; Path=/portal/admin" {
		t.Fatalf("root upstream cookie: %q %v", got, ok)
	}
}

func TestStreamFailureDoesNotRetryPost(t *testing.T) {
	var calls atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: first\n\n"))
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	g := httptest.NewServer(New(&config.Config{Mappings: []config.Mapping{{Prefix: "/api", ID: "api", Type: "api", Target: u}}}))
	defer g.Close()
	req, _ := http.NewRequest("POST", g.URL+"/api", strings.NewReader("{}"))
	req.Header.Set("Idempotency-Key", "test")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if !strings.HasPrefix(string(b), "data: first\n\n") {
		t.Fatalf("unexpected stream %q", b)
	}
	if calls.Load() != 1 {
		t.Fatalf("POST count: %d", calls.Load())
	}
}
