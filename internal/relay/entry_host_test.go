package relay

import (
	"bytes"
	"decision-gateway/internal/config"
	"decision-gateway/internal/events"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWebEntryPageAndAssets(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.URL.Path) }))
	defer up.Close()
	target, _ := url.Parse(up.URL)
	g := New(&config.Config{Mappings: []config.Mapping{{Prefix: "/portal", ID: "web", Type: "web", Target: target, EntryPath: "/frame_sk.jsp"}}})
	for _, tc := range []struct {
		path, want string
		status     int
	}{{"/portal", "/portal/frame_sk.jsp", 307}, {"/portal/", "/portal/frame_sk.jsp", 307}, {"/portal/frame_sk.jsp", "/frame_sk.jsp", 200}, {"/portal/images/style.css", "/images/style.css", 200}} {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", "http://gateway"+tc.path, nil))
		actual := w.Body.String()
		if w.Code != 200 {
			actual = w.Header().Get("Location")
		}
		if w.Code != tc.status || actual != tc.want {
			t.Fatalf("%s: %d %s", tc.path, w.Code, actual)
		}
	}
}
func TestDedicatedWebHostsIsolateRootPaths(t *testing.T) {
	server := func(label string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Forwarded-Host") == "attacker" {
				t.Error("untrusted forwarded host")
			}
			w.Header().Add("Set-Cookie", "session="+label+"; Domain=upstream.example; Path=/; HttpOnly")
			io.WriteString(w, label+":"+r.URL.Path)
		}))
	}
	jira, open := server("jira"), server("open")
	defer jira.Close()
	defer open.Close()
	ju, _ := url.Parse(jira.URL)
	ou, _ := url.Parse(open.URL)
	g := New(&config.Config{Listen: "127.0.0.1:4040", Mappings: []config.Mapping{{Prefix: "/web/jira", ID: "jira", Type: "web", Target: ju, PublicHost: "jira.localhost"}, {Prefix: "/web/open", ID: "open", Type: "web", Target: ou, WebRoot: true, PublicHost: "open.localhost"}, {Prefix: "/api", ID: "api", Type: "api", Target: ou}}})
	for _, tc := range []struct{ host, path, want string }{{"jira.localhost:4040", "/secure/Dashboard.jspa", "jira:/secure/Dashboard.jspa"}, {"jira.localhost:4040", "/api/data", "jira:/api/data"}, {"open.localhost:4040", "/api/data", "open:/api/data"}, {"jira.localhost:4040", "/s/style.css", "jira:/s/style.css"}} {
		req := httptest.NewRequest("GET", "http://"+tc.host+tc.path, nil)
		req.Header.Set("X-Forwarded-Host", "attacker")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != 200 || w.Body.String() != tc.want {
			t.Fatalf("%s%s: %d %s", tc.host, tc.path, w.Code, w.Body.String())
		}
		cookie := w.Header().Get("Set-Cookie")
		if strings.Contains(strings.ToLower(cookie), "domain=") || !strings.Contains(cookie, "Path=/") {
			t.Fatal("cookie not host scoped", cookie)
		}
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:4040/web/jira/secure/Dashboard.jspa?test=1", nil))
	if w.Code != 307 || w.Header().Get("Location") != "http://jira.localhost:4040/secure/Dashboard.jspa?test=1" {
		t.Fatal(w.Code, w.Header())
	}
	w = httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("POST", "http://127.0.0.1:4040/web/jira/login", strings.NewReader("private-body")))
	if w.Code != 409 {
		t.Fatal("POST replayed across hosts", w.Code)
	}
	w = httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "http://unknown.example:4040/api", nil))
	if w.Code != 421 {
		t.Fatal("unknown host accepted", w.Code)
	}
}

func TestHostDiagnosticDoesNotCountAsApplicationRequest(t *testing.T) {
	var output bytes.Buffer
	reporter := events.NewVersion(&output, 2)
	target, _ := url.Parse("http://127.0.0.1:1")
	g := New(&config.Config{Mappings: []config.Mapping{{Prefix: "/jira", ID: "jira", Type: "web", PublicHost: "jira.localhost", Target: target}}})
	g.Observe(reporter)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "http://jira.localhost/__gateway/host-check", nil))
	reporter.Flush()
	if w.Code != 200 || output.Len() != 0 {
		t.Fatal("diagnostic polluted request metrics", w.Code, output.String())
	}
}
