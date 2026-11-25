package relay

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"decision-gateway/internal/config"
)

func TestWebSocketRelay(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/socket.io/" || r.Header.Get("Upgrade") != "websocket" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprint(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		rw.Flush()
		io.Copy(conn, rw)
	}))
	defer up.Close()
	target, _ := url.Parse(up.URL)
	g := httptest.NewServer(New(&config.Config{Mappings: []config.Mapping{
		{Prefix: "/web", ID: "web", Type: "web", WebRoot: true, Target: target},
		{Prefix: "/api", ID: "api", Type: "api", Target: target},
	}}))
	defer g.Close()
	for _, tc := range []struct {
		path   string
		status int
	}{{"/ws/socket.io/?EIO=4&transport=websocket", 101}, {"/api/ws", 400}} {
		u, _ := url.Parse(g.URL)
		conn, err := net.DialTimeout("tcp", u.Host, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: keep-alive, Upgrade\r\nUpgrade: websocket\r\n\r\n", tc.path, u.Host)
		reader := bufio.NewReader(conn)
		resp, err := http.ReadResponse(reader, nil)
		if err != nil {
			conn.Close()
			t.Fatal(err)
		}
		if resp.StatusCode != tc.status {
			conn.Close()
			t.Fatalf("%s: got %d, want %d", tc.path, resp.StatusCode, tc.status)
		}
		if tc.status == 101 {
			if _, err = conn.Write([]byte("hello")); err != nil {
				t.Fatal(err)
			}
			b := make([]byte, 5)
			if _, err = io.ReadFull(reader, b); err != nil || string(b) != "hello" {
				t.Fatalf("websocket relay: %q %v", b, err)
			}
		}
		conn.Close()
	}
}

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

func TestRootWebRouting(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<script src="/static/loader.js"></script>`)
		case "/static/loader.js", "/_app/entry.js", "/api/config":
			io.WriteString(w, "web:"+r.URL.Path)
		case "/login":
			w.Header().Add("Set-Cookie", "session=ok; Path=/; HttpOnly")
			w.Header().Set("Location", "/auth")
			w.WriteHeader(http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer up.Close()
	target, _ := url.Parse(up.URL)
	g := httptest.NewServer(New(&config.Config{Mappings: []config.Mapping{
		{Prefix: "/webai", ID: "web", Type: "web", WebRoot: true, Target: target},
		{Prefix: "/api-model", ID: "api", Type: "api", Target: target},
	}}))
	defer g.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, path := range []string{"/", "/static/loader.js", "/_app/entry.js", "/api/config"} {
		resp, err := client.Get(g.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		if path == "/" && resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("root HTML cache control: %q", resp.Header.Get("Cache-Control"))
		}
		if path == "/static/loader.js" && resp.Header.Get("Cache-Control") == "no-store" {
			t.Fatal("static asset cache changed")
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
	}
	resp, err := client.Get(g.URL + "/webai/?q=test")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("Location") != "/?q=test" {
		t.Fatalf("entry redirect: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, err = client.Get(g.URL + "/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Location") != "/auth" || !strings.Contains(resp.Header.Get("Set-Cookie"), "Path=/") {
		t.Fatalf("login headers: %v", resp.Header)
	}
	resp, err = client.Get(g.URL + "/api-model/config")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("explicit API mapping was not preferred: %d", resp.StatusCode)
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

func TestRootRelativeRequestsUseReferringWebMapping(t *testing.T) {
	service := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, name+":"+r.URL.Path) }))
	}
	talk := service("talk")
	defer talk.Close()
	root := service("root")
	defer root.Close()
	talkURL, _ := url.Parse(talk.URL)
	rootURL, _ := url.Parse(root.URL)
	g := New(&config.Config{Mappings: []config.Mapping{{Prefix: "/talk", ID: "talk", Type: "web", Target: talkURL}, {Prefix: "/open", ID: "root", Type: "web", WebRoot: true, Target: rootURL}, {Prefix: "/api", ID: "registered", Type: "api", Target: rootURL}}})
	for _, tc := range []struct{ name, path, referer, want string }{
		{"talk root API", "/api/jobs", "http://gateway/talk/", "root:/jobs"},
		{"talk unregistered API", "/v1/jobs", "http://gateway/talk/", "talk:/v1/jobs"},
		{"root remains root after previous web page", "/", "http://gateway/talk/", "root:/"},
		{"root application", "/v1/jobs", "http://gateway/", "root:/v1/jobs"},
		{"foreign referrer", "/v1/jobs", "http://other/talk/", "root:/v1/jobs"},
		{"without referrer", "/v1/jobs", "", "root:/v1/jobs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://gateway"+tc.path, nil)
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			w := httptest.NewRecorder()
			g.ServeHTTP(w, req)
			if w.Code != 200 || w.Body.String() != tc.want {
				t.Fatalf("status=%d body=%q", w.Code, w.Body.String())
			}
		})
	}
}
