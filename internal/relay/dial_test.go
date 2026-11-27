package relay

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"decision-gateway/internal/config"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestResolvedAddressPolicy(t *testing.T) {
	dialer := targetDialer()
	for _, tc := range []struct {
		address string
		allowed bool
	}{{"127.0.0.1:443", true}, {"192.168.20.2:443", true}, {"203.0.113.2:443", true}, {"169.254.169.254:443", false}, {"0.0.0.0:443", false}, {"224.0.0.1:443", false}, {"[fe80::1]:443", false}, {"[::]:443", false}} {
		err := dialer.ControlContext(context.Background(), "tcp", tc.address, nil)
		if (err == nil) != tc.allowed {
			t.Errorf("%s: %v", tc.address, err)
		}
	}
}
func TestDomainTargetPreservesTLSHostVerification(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != "example.com" {
			t.Errorf("lost TLS server name: %s", r.TLS.ServerName)
		}
		w.WriteHeader(204)
	}))
	defer upstream.Close()
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	for _, tc := range []struct {
		host   string
		status int
	}{{"example.com", 204}, {"wrong.invalid", 502}} {
		target, _ := url.Parse("https://" + tc.host)
		g := New(&config.Config{Mappings: []config.Mapping{{Prefix: "/api", Type: "api", ID: "test-service", Target: target}}})
		g.apiTransport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		// Resolve test hostnames to our isolated loopback fixture; TLS still checks
		// the configured hostname instead of trusting the numeric dial address.
		g.apiTransport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != tc.host+":443" {
				t.Errorf("lost target hostname: %s", address)
			}
			return targetDialer().DialContext(ctx, network, upstream.Listener.Addr().String())
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", "http://gateway/api", nil))
		if w.Code != tc.status {
			t.Errorf("%s: status %d", tc.host, w.Code)
		}
	}
}
