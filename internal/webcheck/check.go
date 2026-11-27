// Package webcheck performs bounded, unauthenticated draft diagnostics. It does
// not serve traffic, execute HTML/JS, resolve key references or persist content.
package webcheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"decision-gateway/internal/config"
	"decision-gateway/internal/netpolicy"
)

const bodyLimit = 2 << 20
const redirectLimit = 5

type Input struct {
	PublicHost   string `json:"public_host"`
	TargetURL    string `json:"target_url"`
	EntryPath    string `json:"entry_path"`
	Kind         string `json:"type"`
	WebRoot      bool   `json:"web_root"`
	GatewayHTTPS bool   `json:"gateway_https"`
}
type Finding struct {
	Code    string `json:"code"`
	Level   string `json:"level"`
	Message string `json:"message"`
}
type Result struct {
	CheckedAt          time.Time `json:"checked_at"`
	Connection         string    `json:"connection"`
	HTTPStatus         int       `json:"http_status,omitempty"`
	Page               string    `json:"page"`
	Redirects          int       `json:"redirects"`
	RedirectStop       string    `json:"redirect_stop,omitempty"`
	Auth               []string  `json:"auth"`
	RootReferences     int       `json:"root_references"`
	ExternalReferences int       `json:"external_references"`
	Frames             int       `json:"frames"`
	Scripts            bool      `json:"scripts"`
	Limited            bool      `json:"limited"`
	Findings           []Finding `json:"findings"`
	Duration           int64     `json:"duration_ms"`
}

func (r *Result) finding(code, level, message string) {
	r.Findings = append(r.Findings, Finding{Code: code, Level: level, Message: message})
}

func Check(ctx context.Context, in Input) Result {
	transport := &http.Transport{Proxy: nil, DialContext: netpolicy.TargetDialer().DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 32 << 10, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	return check(ctx, in, transport)
}
func check(parent context.Context, in Input, transport *http.Transport) (result Result) {
	start := time.Now()
	result = Result{CheckedAt: start.UTC(), Connection: "not_checked", Page: "not_checked", Auth: []string{}, Findings: []Finding{}}
	defer func() { result.Duration = time.Since(start).Milliseconds() }()
	if err := config.ValidateWebHost(in.PublicHost, in.Kind); err != nil {
		result.finding("invalid_host", "error", "전용 호스트명을 확인하세요. 포트·프로토콜 없는 웹 서비스 DNS 이름을 입력하세요.")
		return
	}
	if in.Kind != "" && in.Kind != "web" && in.Kind != "api" {
		result.finding("invalid_type", "error", "서비스 유형을 확인하세요.")
		return
	}
	target, err := config.ValidateTargetURL(in.TargetURL, in.GatewayHTTPS)
	if err != nil {
		result.finding("invalid_target", "error", "기준 주소를 확인하세요. 내부 IP 또는 HTTPS 도메인 주소를 입력하세요.")
		return
	}
	if err = config.ValidateEntryPath(in.EntryPath, in.Kind); err != nil {
		result.finding("invalid_entry", "error", "시작 페이지는 웹 서비스의 /로 시작하는 경로여야 하며 쿼리·외부 주소·상위 경로 이동을 포함할 수 없습니다.")
		return
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	if in.Kind == "api" {
		result.Connection = probeConnection(ctx, target, transport)
		if result.Connection != "ok" {
			result.finding(result.Connection, "error", connectionMessage(result.Connection))
		}
		result.finding("transport_only", "info", "API 검사는 TCP/TLS 연결만 확인합니다. API 키·인증·모델 응답은 검사하지 않습니다.")
		return
	}
	entry, _ := config.WebEntryURL(target, in.EntryPath)
	if in.EntryPath == "" && fileLike(target.Path) {
		result.finding("file_base", "warning", "기준 주소가 문서 파일처럼 보입니다. 시작 페이지로 분리하면 파일 뒤에 / 또는 리소스 경로가 붙는 것을 피할 수 있습니다.")
	}
	if in.EntryPath != "" {
		result.finding("separate_entry", "info", "기준 경로와 시작 페이지를 분리한 주소를 검사합니다. 실행 중인 Gateway는 변경하지 않습니다.")
	}
	var trace traceState
	request, _ := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace.callbacks()), "GET", entry.String(), nil)
	request.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1")
	client := &http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > redirectLimit {
			result.RedirectStop = "redirect_limit"
			return http.ErrUseLastResponse
		}
		policyURL := *req.URL
		policyURL.RawQuery = ""
		policyURL.ForceQuery = false
		policyURL.Fragment = ""
		policyURL.RawFragment = ""
		if _, err := config.ValidateTargetURL(policyURL.String(), in.GatewayHTTPS); err != nil {
			result.RedirectStop = "redirect_policy"
			return http.ErrUseLastResponse
		}
		if origin(req.URL) != origin(entry) {
			result.RedirectStop = "external_origin"
			return http.ErrUseLastResponse
		}
		result.Redirects++
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		result.Connection = trace.failure(ctx, err)
		result.finding(result.Connection, "error", connectionMessage(result.Connection))
		return
	}
	defer response.Body.Close()
	result.Connection = "ok"
	result.HTTPStatus = response.StatusCode
	if result.RedirectStop != "" {
		result.Page = "redirect_review"
		result.finding(result.RedirectStop, "warning", "리다이렉트가 검사 범위를 벗어나 중단했습니다. 외부 로그인·주소 이동 또는 반복 여부를 브라우저에서 확인하세요.")
	}
	for _, value := range response.Header.Values("WWW-Authenticate") {
		for _, name := range []string{"Basic", "Digest", "Negotiate", "NTLM", "Bearer"} {
			if challengePresent(value, name) && !contains(result.Auth, name) {
				result.Auth = append(result.Auth, name)
			}
		}
	}
	if contains(result.Auth, "NTLM") || contains(result.Auth, "Negotiate") {
		result.finding("connection_auth", "warning", "서버가 통합 인증 방식을 사용합니다. 연결 유지·브라우저 인증 정책에 따른 호환성 검증이 필요하며 단순 중계만으로 로그인을 보장할 수 없습니다.")
	}
	if response.StatusCode == 401 {
		result.Page = "authentication_required"
		result.finding("authentication_required", "warning", "서버가 인증을 요구합니다(401). 루트 지원 설정으로 해결된다고 판단할 수 없습니다.")
	} else if response.StatusCode == 403 {
		result.Page = "access_denied"
		result.finding("access_denied", "warning", "서버가 접근을 거부했습니다(403). 권한·접근 정책과 전달 경로를 확인하세요.")
	} else if response.StatusCode == 404 {
		result.Page = "not_found"
		result.finding("not_found", "warning", "요청한 페이지를 찾지 못했습니다(404). 기준 주소와 시작 페이지를 확인하세요.")
	} else if response.StatusCode >= 400 {
		result.Page = "server_response_error"
		result.finding("http_error", "warning", "서버가 오류 상태를 반환했습니다. 접속 성공과 페이지 사용 가능 여부는 다릅니다.")
	} else if result.Page == "not_checked" {
		result.Page = "response_received"
	}
	for _, cookie := range response.Cookies() {
		if cookie.Secure && !in.GatewayHTTPS {
			result.finding("secure_cookie", "warning", "서버가 Secure 쿠키를 사용하지만 Gateway 접속은 HTTP입니다. 로그인 세션이 유지되지 않을 수 있습니다.")
			break
		}
	}
	if response.Header.Get("Content-Security-Policy") != "" {
		result.finding("csp", "info", "콘텐츠 보안 정책이 있습니다. 다른 주소·경로로 중계할 때 브라우저 확인이 필요합니다.")
	}
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if contentType != "text/html" && contentType != "application/xhtml+xml" {
		result.finding("not_html", "info", "HTML 응답이 아니므로 웹 경로 호환성은 판단하지 않았습니다.")
		return
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, bodyLimit+1))
	if err != nil {
		result.Limited = true
		code := "body_read_failed"
		if ctx.Err() != nil {
			code = "body_timeout"
		}
		result.finding(code, "warning", "본문을 끝까지 읽지 못해 페이지 호환성 판단이 제한됩니다.")
	}
	if len(body) > bodyLimit {
		body = body[:bodyLimit]
		result.Limited = true
		result.finding("body_limit", "warning", "본문 검사 용량을 초과해 일부 HTML만 분석했습니다.")
	}
	hints := analyzeHTML(body, response.Request.URL)
	result.RootReferences = hints.root
	result.ExternalReferences = hints.external
	result.Frames = hints.frames
	result.Scripts = hints.scripts
	if hints.limited {
		result.Limited = true
		result.finding("analysis_limit", "warning", "HTML 구조 분석 한도에 도달해 일부 단서만 확인했습니다.")
	}
	if hints.root > 0 {
		if in.WebRoot || in.PublicHost != "" {
			result.finding("root_references", "info", "루트 경로의 리소스·링크가 있습니다. 기본 웹앱 설정으로도 전체 동작이 보장되지는 않습니다.")
		} else {
			result.finding("root_review", "warning", "공개 접두사 밖의 루트 경로를 사용하는 단서가 있습니다. 기본 웹앱 점유·다른 서비스와의 충돌을 검토하세요.")
		}
	}
	if hints.external > 0 {
		result.finding("external_references", "warning", "다른 출처의 리소스·링크 단서가 있습니다. 검사에서는 해당 주소에 접속하지 않았습니다.")
	}
	if hints.frames > 0 {
		result.finding("frames", "info", "프레임 내부의 페이지와 후속 리소스는 별도 브라우저 확인이 필요합니다.")
	}
	result.finding("browser_review", "info", "정적 HTML 단서만 확인했습니다. JavaScript 실행·로그인·후속 CSS/JS 요청의 동작은 브라우저에서 확인해야 합니다.")
	return
}
func fileLike(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".jsp", ".jspx", ".asp", ".aspx", ".php", ".html", ".htm":
		return true
	}
	return false
}
func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return strings.ToLower(u.Scheme + "://" + net.JoinHostPort(u.Hostname(), port))
}
func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func challengePresent(value, name string) bool {
	for _, part := range strings.Split(value, ",") {
		fields := strings.Fields(part)
		if len(fields) > 0 && strings.EqualFold(fields[0], name) {
			return true
		}
	}
	return false
}
func probeConnection(ctx context.Context, u *url.URL, t *http.Transport) string {
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	conn, err := t.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		var state traceState
		return state.failure(ctx, err)
	}
	defer conn.Close()
	if u.Scheme == "https" {
		cfg := t.TLSClientConfig.Clone()
		cfg.ServerName = u.Hostname()
		tlsConn := tls.Client(conn, cfg)
		if err = tlsConn.HandshakeContext(ctx); err != nil {
			if ctx.Err() != nil {
				return "timeout"
			}
			return "tls_failed"
		}
	}
	return "ok"
}

type traceState struct {
	mu                       sync.Mutex
	tlsFailed, connectFailed bool
}

func (s *traceState) callbacks() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{ConnectDone: func(_, _ string, err error) { s.mu.Lock(); s.connectFailed = err != nil; s.mu.Unlock() }, TLSHandshakeDone: func(_ tls.ConnectionState, err error) { s.mu.Lock(); s.tlsFailed = err != nil; s.mu.Unlock() }}
}
func (s *traceState) failure(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.Canceled) {
		return "cancelled"
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns_failed"
	}
	s.mu.Lock()
	tlsFailed, connectFailed := s.tlsFailed, s.connectFailed
	s.mu.Unlock()
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	if tlsFailed || errors.As(err, &cert) || errors.As(err, &unknown) || errors.As(err, &hostname) {
		return "tls_failed"
	}
	var n net.Error
	if errors.As(err, &n) && n.Timeout() {
		if connectFailed {
			return "connect_timeout"
		}
		return "response_timeout"
	}
	var op *net.OpError
	if connectFailed || errors.As(err, &op) && op.Op == "dial" {
		return "connect_failed"
	}
	return "request_failed"
}
func connectionMessage(code string) string {
	switch code {
	case "dns_failed":
		return "대상 호스트의 DNS 이름을 확인하지 못했습니다."
	case "tls_failed":
		return "TLS 인증서 또는 호스트 검증에 실패했습니다. 인증서 검증을 끄지 않고 서버 인증서를 확인하세요."
	case "cancelled":
		return "검사를 취소했습니다."
	case "timeout", "connect_timeout":
		return "연결 제한시간을 초과했습니다. 네트워크·대상 서버 상태를 확인하세요."
	case "response_timeout":
		return "서버 응답 대기시간을 초과했습니다."
	case "connect_failed":
		return "대상 서버에 연결하지 못했습니다."
	default:
		return "응답을 확인하지 못했습니다."
	}
}
