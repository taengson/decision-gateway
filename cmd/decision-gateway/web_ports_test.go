package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"decision-gateway/internal/config"
	"decision-gateway/internal/relay"
)

func TestServicePortsRouteRootRequests(t *testing.T) {
	backend := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			_, _ = io.WriteString(w, name+":"+r.URL.Path+":"+r.Header.Get("X-Forwarded-Host"))
		}))
	}
	mail, jira := backend("mail"), backend("jira")
	defer mail.Close()
	defer jira.Close()
	mu, _ := url.Parse(mail.URL)
	ju, _ := url.Parse(jira.URL)
	listeners := make([]net.Listener, 3)
	for i := range listeners {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listeners[i] = l
	}
	port := func(i int) int { return listeners[i].Addr().(*net.TCPAddr).Port }
	c := &config.Config{Listen: listeners[0].Addr().String(), LANHTTP: true, Mappings: []config.Mapping{
		{Prefix: "/web/mail", ID: "mail", Type: "web", Target: mu, PublicHost: "mail.localhost", LANWebPort: port(1)},
		{Prefix: "/web/jira", ID: "jira", Type: "web", Target: ju, PublicHost: "jira.localhost", LANWebPort: port(2)},
	}}
	s := &http.Server{Handler: relay.New(c)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveListeners(ctx, s, listeners, false) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	client := &http.Client{Timeout: 3 * time.Second}
	for i, name := range []string{"mail", "jira"} {
		resp, err := client.Get("http://" + c.Listen + "/web/" + name)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := name + ":/login:127.0.0.1:" + strconv.Itoa(port(i+1))
		if resp.StatusCode != 200 || string(body) != want {
			t.Fatalf("%s: %d %q want %q", name, resp.StatusCode, body, want)
		}
	}
	results := make(chan error, 10)
	for i := 0; i < cap(results); i++ {
		go func(index int) {
			service := 1 + index%2
			resp, err := client.Get("http://" + listeners[service].Addr().String() + "/assets/site.css")
			if err != nil {
				results <- err
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				results <- fmt.Errorf("status %d", resp.StatusCode)
				return
			}
			results <- nil
		}(i)
	}
	for i := 0; i < cap(results); i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	req, _ := http.NewRequest("GET", "http://"+listeners[1].Addr().String()+"/login", nil)
	req.Host = "untrusted.example"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 421 {
		t.Fatalf("unexpected Host accepted: %d", resp.StatusCode)
	}
}
