package relay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"decision-gateway/internal/events"
	"decision-gateway/internal/relay"
)

func observedRequest(t *testing.T, target, path string) (events.Event, string) {
	t.Helper()
	var buffer bytes.Buffer
	reporter := events.NewVersion(&buffer, 2)
	g := relay.New(load(t, `{"mappings":[{"prefix":"/api","target_url":"`+target+`","type":"api"}]}`))
	g.Observe(reporter)
	server := httptest.NewServer(g)
	defer server.Close()
	request, _ := http.NewRequest("POST", server.URL+path, strings.NewReader("PRIVATE_BODY_MARKER"))
	request.Header.Set("Authorization", "Bearer PRIVATE_KEY_MARKER")
	request.Header.Set("Cookie", "PRIVATE_COOKIE_MARKER")
	request.Header.Set("X-Forwarded-For", "203.0.113.123")
	resp, err := http.DefaultClient.Do(request)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	// The response can finish before the deferred observation reaches the queue.
	server.Close()
	reporter.Flush()
	decoder := json.NewDecoder(&buffer)
	var end events.Event
	for decoder.More() {
		var e events.Event
		if err := decoder.Decode(&e); err != nil {
			t.Fatal(err)
		}
		if e.Type == "request_end" {
			end = e
		}
	}
	if end.Type == "" {
		t.Fatal("no terminal observation")
	}
	return end, buffer.String()
}
func TestMonitoringStatusAndPrivacy(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		status        int
		kind          string
	}{{"http", "text/plain", 504, "http"}, {"sse", "text/event-stream; charset=utf-8", 200, "sse"}} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.content)
				w.WriteHeader(tc.status)
				w.Write([]byte("PRIVATE_RESPONSE_MARKER"))
			}))
			defer upstream.Close()
			e, wire := observedRequest(t, upstream.URL, "/api/PRIVATE_PATH_MARKER?PRIVATE_QUERY_MARKER=1")
			if e.ClientIP != "127.0.0.1" {
				t.Fatalf("wrong peer IP: %q", e.ClientIP)
			}
			if e.Status != tc.status || e.Kind != tc.kind || e.Source != "upstream" || e.Connect == nil || e.TTFB == nil || e.TLS != nil {
				t.Fatalf("invalid measurements: %+v", e)
			}
			if tc.status == 504 && (e.ErrorCode != "upstream_5xx" || e.Outcome != "failed") {
				t.Fatalf("upstream timeout mislabeled: %+v", e)
			}
			for _, secret := range []string{"PRIVATE_", upstream.URL, "203.0.113.123"} {
				if strings.Contains(wire, secret) {
					t.Fatalf("telemetry contains private data: %s", secret)
				}
			}
		})
	}
}
func TestMonitoringConnectionTLSAndPartialBody(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	target := dead.URL
	dead.Close()
	e, _ := observedRequest(t, target, "/api")
	if e.Status != 502 || e.ErrorCode != "connection_refused" || e.Stage != "connect" {
		t.Fatalf("connection refusal: %+v", e)
	}
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer tlsServer.Close()
	e, _ = observedRequest(t, tlsServer.URL, "/api")
	if e.ErrorCode != "tls_failure" || e.Stage != "tls" || e.TLS == nil {
		t.Fatalf("TLS classification: %+v", e)
	}
	partial := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10000")
		w.WriteHeader(200)
		w.Write([]byte("short"))
		w.(http.Flusher).Flush()
	}))
	defer partial.Close()
	e, _ = observedRequest(t, partial.URL, "/api")
	if e.Status != 200 || e.Outcome != "failed" || e.ErrorCode != "transfer_failure" {
		t.Fatalf("partial body must retain 200: %+v", e)
	}
}
func TestMonitoringClientCancellation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer upstream.Close()
	var buffer bytes.Buffer
	reporter := events.NewVersion(&buffer, 2)
	g := relay.New(load(t, `{"mappings":[{"prefix":"/api","target_url":"`+upstream.URL+`","type":"api"}]}`))
	g.Observe(reporter)
	request := httptest.NewRequest("GET", "http://gateway/api", nil)
	ctx, cancel := context.WithCancel(request.Context())
	cancel()
	g.ServeHTTP(httptest.NewRecorder(), request.WithContext(ctx))
	reporter.Flush()
	decoder := json.NewDecoder(&buffer)
	for decoder.More() {
		var e events.Event
		decoder.Decode(&e)
		if e.Type == "request_end" {
			if e.Outcome != "canceled" || e.ErrorCode != "client_canceled" {
				t.Fatalf("cancellation: %+v", e)
			}
			return
		}
	}
	t.Fatal("no cancellation event")
}
