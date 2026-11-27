package main

import (
	"context"
	"decision-gateway/internal/webcheck"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestProbeScopeAndTLS(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if got := probe(context.Background(), "http://"+l.Addr().String()+"/ignored"); got.Result != "tcp_ok" {
		t.Fatal(got)
	}
	if got := probe(context.Background(), "ftp://127.0.0.1"); got.Result != "failed" {
		t.Fatal(got)
	}
	s := httptest.NewTLSServer(nil)
	defer s.Close()
	if got := probe(context.Background(), s.URL); got.Result != "failed" {
		t.Fatalf("untrusted TLS must fail: %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := probe(ctx, "http://"+l.Addr().String()); got.Result != "cancelled" {
		t.Fatal(got)
	}
}

func TestDraftCheckNeedsNoManagerOrVault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<link href="/css/app.css">`)
	}))
	defer server.Close()
	service := &Service{}
	result, err := service.CheckMappingDraft(MappingCheckRequest{ID: "draft_test_1", Input: webcheck.Input{TargetURL: server.URL}})
	if err != nil || result.HTTPStatus != 200 || result.RootReferences != 1 {
		t.Fatal(result, err)
	}
	if service.diagCancel != nil || service.diagID != "" {
		t.Fatal("check slot not released")
	}
}
func TestDraftCheckCancellationIsScoped(t *testing.T) {
	reached := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(reached); <-r.Context().Done() }))
	defer server.Close()
	service := &Service{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.CheckMappingDraft(MappingCheckRequest{ID: "draft_active", Input: webcheck.Input{TargetURL: server.URL}})
	}()
	<-reached
	service.CancelMappingCheck("old_request")
	service.diagMu.Lock()
	active := service.diagID == "draft_active"
	service.diagMu.Unlock()
	if !active {
		t.Fatal("stale cancel cleared new check")
	}
	if _, err := service.CheckMappingDraft(MappingCheckRequest{ID: "duplicate", Input: webcheck.Input{TargetURL: server.URL}}); err == nil {
		t.Fatal("concurrent check accepted")
	}
	service.CancelMappingCheck("draft_active")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not stop request")
	}
}
