package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
	"time"
)

func TestWebServicesSaveAndRun(t *testing.T) {
	if _, err := exec.LookPath("haproxy"); err != nil {
		t.Skip("HAProxy not installed")
	}
	server := func(body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	}
	a, b := server("first"), server("second")
	defer a.Close()
	defer b.Close()
	free := func() string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := ln.Addr().String()
		ln.Close()
		return address
	}
	address1, address2 := free(), free()
	for address1 == address2 {
		address2 = free()
	}
	services := []WebService{{Name: "A", Listen: address1, Target: a.URL, Mode: "http"}, {Name: "B", Listen: address2, Target: b.URL, Mode: "http"}}
	s := &Service{haConfigDir: t.TempDir()}
	if err := s.SaveWebServices(services); err != nil {
		t.Fatal(err)
	}
	invalid := append([]WebService(nil), services...)
	invalid[1].Listen = invalid[0].Listen
	if err := s.SaveWebServices(invalid); err == nil {
		t.Fatal("duplicate port accepted")
	}
	loaded, err := s.LoadWebServices()
	if err != nil || len(loaded) != 2 || loaded[1].Listen != address2 {
		t.Fatalf("valid saved configuration changed: %#v %v", loaded, err)
	}
	if err := s.StartWebServices(); err != nil {
		t.Fatal(err)
	}
	defer s.StopHAProxy()
	for i, address := range []string{address1, address2} {
		var resp *http.Response
		for j := 0; j < 30; j++ {
			resp, err = http.Get("http://" + address + "/")
			if err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := []string{"first", "second"}[i]
		if string(body) != want {
			t.Fatalf("service %d: got %q", i, body)
		}
	}
	if len(s.HAProxyStatus().Services) != 2 {
		t.Fatal("running services missing")
	}
	s.StopHAProxy()
	if s.HAProxyStatus().Running {
		t.Fatal("HAProxy still running")
	}
}
