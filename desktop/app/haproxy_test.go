package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestHAProxyGUIStartAndStop(t *testing.T) {
	if _, err := exec.LookPath("haproxy"); err != nil {
		t.Skip("HAProxy not installed")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("test backend " + r.Host + " " + r.URL.Path))
	}))
	defer backend.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := ln.Addr().String()
	ln.Close()
	s := &Service{}
	defer s.StopHAProxy()
	if err := s.StartHAProxy(listen, backend.URL+"/example", "http"); err != nil {
		t.Fatal(err)
	}
	if err := s.StartHAProxy(listen, backend.Listener.Addr().String(), "http"); err == nil {
		t.Fatal("accepted second process")
	}
	var body []byte
	for i := 0; i < 30; i++ {
		resp, err := http.Get("http://" + listen + "/example")
		if err == nil {
			body, err = io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if string(body) != "test backend "+backend.Listener.Addr().String()+" /example" {
		t.Fatalf("unexpected response: %q", body)
	}
	if !s.HAProxyStatus().Running {
		t.Fatal("process not running")
	}
	s.StopHAProxy()
	if s.HAProxyStatus().Running {
		t.Fatal("process still running")
	}
}

func TestHAProxyHTTPSExternal(t *testing.T) {
	target := os.Getenv("DECISION_TEST_HTTPS_URL")
	if target == "" {
		t.Skip("external HTTPS target not configured")
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" {
		t.Fatal("invalid external test URL")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := ln.Addr().String()
	ln.Close()
	s := &Service{}
	defer s.StopHAProxy()
	if err := s.StartHAProxy(listen, target, "http"); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var resp *http.Response
	for i := 0; i < 30; i++ {
		resp, err = client.Get("http://" + listen + u.RequestURI())
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 503 || resp.StatusCode == 502 {
		t.Fatalf("proxy returned %d", resp.StatusCode)
	}
	t.Logf("proxied HTTP status: %d", resp.StatusCode)
}

func TestHAProxyRejectsUntrustedTLS(t *testing.T) {
	if _, err := exec.LookPath("haproxy"); err != nil {
		t.Skip("HAProxy not installed")
	}
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("unexpected")) }))
	defer backend.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := ln.Addr().String()
	ln.Close()
	s := &Service{}
	defer s.StopHAProxy()
	if err := s.StartHAProxy(listen, backend.URL, "http"); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	var resp *http.Response
	for i := 0; i < 30; i++ {
		resp, err = client.Get("http://" + listen + "/")
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Fatalf("untrusted certificate accepted: HTTP %d", resp.StatusCode)
	}
}
