package webcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func hasFinding(r Result, code string) bool {
	for _, f := range r.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}
func TestHTMLHintsIgnoreExecutableText(t *testing.T) {
	body := `<!-- <img src="/fake"> --><script>let example='<img src="/fake">';</script><script SRC='/s/batch.js'></script><link href="/s/batch.css"><img src='https://outside.example/image.png'><iframe src='/app'></iframe>`
	page, _ := url.Parse("https://service.example/page")
	h := analyzeHTML([]byte(body), page)
	if h.root != 3 || h.external != 1 || h.frames != 1 || !h.scripts {
		t.Fatalf("wrong hints: %+v", h)
	}
}
func TestDraftWebCheckStatusHintsAndPrivacy(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("diagnostic sent credentials")
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Set-Cookie", "session=PRIVATE_COOKIE; Secure; Path=/")
		w.Header().Set("WWW-Authenticate", `Negotiate, Basic realm="PRIVATE_REALM"`)
		w.WriteHeader(401)
		fmt.Fprint(w, `<script src="/s/style.js"></script><link href='/s/style.css'><p>PRIVATE_BODY</p>`)
	}))
	defer server.Close()
	r := Check(context.Background(), Input{TargetURL: server.URL, Kind: "web"})
	if r.Connection != "ok" || r.HTTPStatus != 401 || r.Page != "authentication_required" || r.RootReferences != 2 || len(r.Auth) != 2 || !hasFinding(r, "secure_cookie") || !hasFinding(r, "root_review") {
		t.Fatalf("wrong result: %+v", r)
	}
	wire, _ := json.Marshal(r)
	if strings.Contains(string(wire), "PRIVATE_") || strings.Contains(string(wire), server.URL) {
		t.Fatal("private response data persisted")
	}
	if calls.Load() != 1 {
		t.Fatal("scanner fetched unrequested resources")
	}
}
func TestEntryURLDoesNotAppendSlashToFile(t *testing.T) {
	seen := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.URL.Path
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "ok")
	}))
	defer server.Close()
	r := Check(context.Background(), Input{TargetURL: server.URL, EntryPath: "/frame_sk.jsp"})
	if r.HTTPStatus != 200 || <-seen != "/frame_sk.jsp" {
		t.Fatal(r)
	}
	r = Check(context.Background(), Input{TargetURL: server.URL + "/frame_sk.jsp"})
	<-seen
	if !hasFinding(r, "file_base") {
		t.Fatal("file base not flagged")
	}
}
func TestRedirectsAreBoundedAndDoNotForwardCookies(t *testing.T) {
	var external atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { external.Add(1) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("redirect reused cookie")
		}
		switch r.URL.Path {
		case "/external":
			http.Redirect(w, r, other.URL+"/login?private=1", 302)
		case "/loop":
			http.Redirect(w, r, "/loop", 302)
		case "/start":
			w.Header().Set("Set-Cookie", "s=PRIVATE")
			http.Redirect(w, r, "/login?ReturnUrl=%2fhome", 302)
		case "/login":
			if r.URL.RawQuery == "" {
				t.Error("same origin query lost")
			}
			w.WriteHeader(401)
		}
	}))
	defer server.Close()
	r := Check(context.Background(), Input{TargetURL: server.URL, EntryPath: "/external"})
	if r.RedirectStop != "external_origin" || external.Load() != 0 {
		t.Fatal("external redirect followed", r)
	}
	r = Check(context.Background(), Input{TargetURL: server.URL, EntryPath: "/loop"})
	if r.RedirectStop != "redirect_limit" || r.Redirects != 5 {
		t.Fatal("redirect loop unbounded", r)
	}
	r = Check(context.Background(), Input{TargetURL: server.URL, EntryPath: "/start"})
	if r.HTTPStatus != 401 || r.Redirects != 1 {
		t.Fatal("valid return URL rejected", r)
	}
}
func TestCheckLimitsCancellationAndTLS(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, strings.Repeat("a", bodyLimit+10))
	}))
	defer server.Close()
	if r := Check(context.Background(), Input{TargetURL: server.URL}); !r.Limited || !hasFinding(r, "body_limit") {
		t.Fatal("body limit absent", r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := Check(ctx, Input{TargetURL: server.URL}); r.Connection != "cancelled" {
		t.Fatal(r)
	}
	tlsServer := httptest.NewTLSServer(nil)
	defer tlsServer.Close()
	if r := Check(context.Background(), Input{TargetURL: tlsServer.URL}); r.Connection != "tls_failed" {
		t.Fatal("untrusted certificate accepted", r)
	}
	if r := Check(context.Background(), Input{TargetURL: "http://outside.example"}); r.Connection != "not_checked" || !hasFinding(r, "invalid_target") {
		t.Fatal(r)
	}
}
func TestAPIProbeDoesNotMakeHTTPRequest(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer server.Close()
	r := Check(context.Background(), Input{TargetURL: server.URL, Kind: "api"})
	if r.Connection != "ok" || r.HTTPStatus != 0 || calls.Load() != 0 {
		t.Fatal(r)
	}
}
