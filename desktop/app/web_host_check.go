package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	gatewayconfig "decision-gateway/internal/config"
	"decision-gateway/internal/netpolicy"
)

type WebHostCheckInput struct {
	Listen    string `json:"listen"`
	TargetURL string `json:"target_url"`
	EntryPath string `json:"entry_path"`
	WebRoot   bool   `json:"web_root"`
	Active    *bool  `json:"active"`
	Host      string `json:"host"`
	Prefix    string `json:"prefix"`
	Port      string `json:"port"`
	HTTPS     bool   `json:"https"`
}
type WebHostCheckResult struct {
	State     string    `json:"state"`
	Message   string    `json:"message"`
	URL       string    `json:"url"`
	CheckedAt time.Time `json:"checked_at"`
}

// CheckWebHost checks this computer's resolution and a gateway-only marker. It
// sends no credentials and doesn't fetch the upstream application's document.
func (s *Service) CheckWebHost(in WebHostCheckInput) WebHostCheckResult {
	result := WebHostCheckResult{State: "invalid", Message: "전용 호스트명과 Gateway 포트를 확인하세요.", CheckedAt: time.Now().UTC()}
	if in.Host == "" || gatewayconfig.ValidateWebHost(in.Host, "web") != nil {
		return result
	}
	port, err := strconv.Atoi(in.Port)
	if err != nil || port < 1 || port > 65535 {
		return result
	}
	in.Port = strconv.Itoa(port)
	host := gatewayconfig.CanonicalHost(in.Host)
	scheme := "http"
	if in.HTTPS {
		scheme = "https"
	}
	result.URL = scheme + "://" + net.JoinHostPort(host, in.Port) + "/"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	localName := strings.HasSuffix(host, ".localhost")
	loopback := "127.0.0.1"
	if h, _, e := net.SplitHostPort(in.Listen); e == nil && net.ParseIP(h).IsLoopback() {
		loopback = h
	}
	var ips []net.IPAddr
	if localName {
		ips = []net.IPAddr{{IP: net.ParseIP(loopback)}}
	} else {
		ips, err = net.DefaultResolver.LookupIPAddr(ctx, host)
	}
	if err != nil || len(ips) == 0 {
		result.State = "dns_missing"
		result.Message = "이 PC에서 호스트명을 해석하지 못했습니다. 로컬 hosts 또는 클라이언트 DNS 설정이 필요합니다."
		return result
	}
	listenIP := net.ParseIP(loopback)
	if h, _, e := net.SplitHostPort(in.Listen); e == nil {
		if ip := net.ParseIP(h); ip != nil && !ip.IsUnspecified() {
			listenIP = ip
		}
	}
	if !in.HTTPS {
		for _, ip := range ips {
			if !ip.IP.Equal(listenIP) {
				result.State = "address_mismatch"
				result.Message = "전용 호스트가 Gateway 수신 IP로 해석되지 않습니다. DNS와 수신 주소를 확인하세요."
				return result
			}
		}
	}
	dialer := netpolicy.TargetDialer()
	control := dialer.ControlContext
	dialer.ControlContext = func(ctx context.Context, network, address string, conn syscall.RawConn) error {
		if err := control(ctx, network, address, conn); err != nil {
			return err
		}
		h, _, _ := net.SplitHostPort(address)
		if !in.HTTPS && !net.ParseIP(h).Equal(listenIP) {
			return errors.New("gateway address mismatch")
		}
		return nil
	}
	transport := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if localName {
			address = net.JoinHostPort(loopback, in.Port)
		}
		return dialer.DialContext(ctx, network, address)
	}, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 2 * time.Second, MaxResponseHeaderBytes: 32 << 10, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, _ := http.NewRequestWithContext(ctx, "GET", result.URL+"__gateway/host-check", nil)
	response, err := client.Do(request)
	if err != nil {
		result.State = "unreachable"
		result.Message = "이름은 해석됐지만 Gateway에 연결하지 못했습니다. 실행 상태·포트·TLS 인증서를 확인하세요."
		return result
	}
	response.Body.Close()
	expected := fmt.Sprintf("%x", sha256.Sum256([]byte(in.Prefix)))
	if response.StatusCode != 200 || response.Header.Get("X-Decision-Gateway-Service") != expected || response.Header.Get("X-Decision-Gateway-Mapping") != gatewayconfig.WebMappingIdentity(gatewayconfig.Mapping{Prefix: in.Prefix, TargetURL: in.TargetURL, EntryPath: in.EntryPath, PublicHost: in.Host, Type: "web", WebRoot: in.WebRoot, Active: in.Active}) {
		result.State = "not_applied"
		result.Message = "이 이름에서 현재 매핑의 Gateway 응답을 확인하지 못했습니다. 설정 저장·적용 또는 실행 버전을 확인하세요."
		return result
	}
	result.State = "ready"
	result.Message = "전용 호스트의 Gateway 매핑 응답을 확인했습니다. .localhost는 로컬 루프백으로 검사하며 브라우저별 이름 해석·로그인·웹앱 전체 동작은 별도 확인이 필요합니다."
	return result
}
