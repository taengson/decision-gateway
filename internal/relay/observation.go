package relay

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync"
	"syscall"
	"time"

	"decision-gateway/internal/events"
)

// Trace callbacks can outlive RoundTrip on cancellation. They never touch the
// handler's local state, response writer, URL, headers or content.
type requestTrace struct {
	mu                            sync.Mutex
	start, connectStart, tlsStart time.Time
	connect, tlsTime, ttfb        *int64
	connectFailed, tlsFailed      bool
}

func elapsed(t time.Time) *int64 { n := int64(time.Since(t)); return &n }
func (t *requestTrace) client() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		ConnectStart: func(_, _ string) { t.mu.Lock(); defer t.mu.Unlock(); t.connectStart = time.Now() },
		ConnectDone: func(_, _ string, err error) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !t.connectStart.IsZero() {
				t.connect = elapsed(t.connectStart)
			}
			t.connectFailed = err != nil
		},
		TLSHandshakeStart: func() { t.mu.Lock(); defer t.mu.Unlock(); t.tlsStart = time.Now() },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !t.tlsStart.IsZero() {
				t.tlsTime = elapsed(t.tlsStart)
			}
			t.tlsFailed = err != nil
		},
		GotFirstResponseByte: func() { t.mu.Lock(); defer t.mu.Unlock(); t.ttfb = elapsed(t.start) },
	}
}
func (t *requestTrace) times(v *events.Telemetry) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v.Connect = t.connect
	v.TLS = t.tlsTime
	v.TTFB = t.ttfb
}
func (t *requestTrace) failure(err error, client context.Context) (string, string) {
	if client.Err() != nil {
		return "client_canceled", "client"
	}
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		return "size_limit", "gateway"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tlsFailed {
		return "tls_failure", "tls"
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return "connection_refused", "connect"
	}
	var n net.Error
	timeout := errors.As(err, &n) && n.Timeout()
	if t.connectFailed {
		if timeout {
			return "connection_timeout", "connect"
		}
		return "connection_failure", "connect"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline", "gateway"
	}
	if timeout {
		return "response_timeout", "response"
	}
	return "upstream_failure", "response"
}
func normalizedMethod(method string) string {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE":
		return method
	}
	return "OTHER"
}

func discoveryOutcome(t *events.Telemetry, status int) {
	if status < 400 {
		return
	}
	t.Outcome = "failed"
	t.Stage = "discovery"
	switch status {
	case 400:
		t.ErrorCode = "invalid_request"
	case 404:
		t.ErrorCode = "discovery_no_match"
	case 503:
		t.ErrorCode = "discovery_unavailable"
	default:
		t.ErrorCode = "unknown"
	}
}
