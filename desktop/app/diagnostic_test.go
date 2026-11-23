package main

import (
	"context"
	"net"
	"net/http/httptest"
	"testing"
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
