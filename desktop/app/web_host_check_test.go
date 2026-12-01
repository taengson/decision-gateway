package main

import (
	"crypto/sha256"
	gatewayconfig "decision-gateway/internal/config"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestLocalWebHostCheckUsesMappingIdentity(t *testing.T) {
	mapping := gatewayconfig.Mapping{Prefix: "/web/test", Type: "web", PublicHost: "test.localhost", TargetURL: "https://service.example", EntryPath: "/login"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Host, "test.localhost:") || r.URL.Path != "/__gateway/host-check" {
			t.Error("hostname or marker lost", r.Host, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("credentials sent")
		}
		w.Header().Set("X-Decision-Gateway-Service", fmt.Sprintf("%x", sha256.Sum256([]byte(mapping.Prefix))))
		w.Header().Set("X-Decision-Gateway-Mapping", gatewayconfig.WebMappingIdentity(mapping))
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	service := &Service{}
	input := WebHostCheckInput{Host: mapping.PublicHost, Prefix: mapping.Prefix, Port: u.Port(), TargetURL: mapping.TargetURL, EntryPath: mapping.EntryPath}
	result := service.CheckWebHost(input)
	if result.State != "ready" {
		t.Fatal(result)
	}
	input.Listen = "192.168.10.10:" + u.Port()
	if result = service.CheckWebHost(input); result.State != "address_mismatch" {
		t.Fatal("localhost cannot reach a gateway bound to a LAN address", result)
	}
	input.Listen = "127.0.0.1:" + u.Port()
	input.EntryPath = "/changed"
	if result = service.CheckWebHost(input); result.State != "not_applied" {
		t.Fatal("stale configuration was treated as applied", result)
	}
	input.Host = "http://test.localhost"
	if result = service.CheckWebHost(input); result.State != "invalid" {
		t.Fatal(result)
	}
}
