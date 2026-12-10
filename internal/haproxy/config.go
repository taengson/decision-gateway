// Package haproxy generates restricted configurations for dedicated web listeners.
// It does not start HAProxy or change the existing Gateway configuration.
package haproxy

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Service uses a dedicated IP listener and an IP or HTTP(S) URL as target.
type Service struct {
	Listen string
	Target string
	Mode   string // http or tcp; HTTPS passthrough requires tcp
	CAFile string // optional CA bundle prepared by the application
}

func targetEndpoint(raw, mode, caFile string) (address, hostHeader, tlsOptions string, err error) {
	if !strings.Contains(raw, "://") {
		address, err = endpoint(raw, false)
		return
	}
	u, e := url.Parse(raw)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.ContainsAny(raw, "\r\n\t ") {
		err = errors.New("올바른 HTTP 또는 HTTPS URL을 입력하세요")
		return
	}
	if mode != "http" {
		err = errors.New("URL을 사용하려면 HTTP 웹 서비스 방식을 선택하세요")
		return
	}
	host := strings.ToLower(u.Hostname())
	if ip, e := netip.ParseAddr(host); e == nil {
		if ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
			err = errors.New("유효한 서버 주소가 아닙니다")
			return
		}
		host = ip.String()
	} else {
		if len(host) > 253 {
			err = errors.New("유효하지 않은 도메인입니다")
			return
		}
		for _, label := range strings.Split(host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				err = errors.New("유효하지 않은 도메인입니다")
				return
			}
			for _, c := range label {
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
					err = errors.New("유효하지 않은 도메인입니다")
					return
				}
			}
		}
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 {
		err = errors.New("유효하지 않은 포트입니다")
		return
	}
	address = net.JoinHostPort(host, strconv.Itoa(n))
	hostHeader = host
	if strings.Contains(host, ":") {
		hostHeader = "[" + host + "]"
	}
	if u.Port() != "" {
		hostHeader = net.JoinHostPort(host, strconv.Itoa(n))
	}
	if u.Scheme == "https" {
		ca := caFile
		if ca == "" {
			ca = systemCAFile()
		}
		if ca == "" {
			err = errors.New("시스템 CA 인증서 파일을 찾을 수 없습니다")
			return
		}
		for _, c := range ca {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/._-", c)) {
				err = errors.New("CA 인증서 경로가 올바르지 않습니다")
				return
			}
		}
		tlsOptions = fmt.Sprintf(" ssl verify required ca-file %s sni str(%s) verifyhost %s", ca, host, host)
	}
	return
}

func systemCAFile() string {
	for _, p := range []string{"/etc/ssl/cert.pem", "/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt"} {
		if fi, e := os.Stat(p); e == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func endpoint(value string, listen bool) (string, error) {
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		return "", errors.New("address must contain an IP literal and port")
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
		return "", errors.New("address must be a specific unicast IP")
	}
	if listen && !ip.IsLoopback() && !ip.IsPrivate() {
		return "", errors.New("listener must use a loopback or private IP")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("invalid port")
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(n)), nil
}

// Generate returns a complete configuration with 30-minute idle timeouts.
// Each service receives a dedicated listener. HTTP mode does not terminate TLS,
// rewrite URLs, or provide authentication; TCP mode passes bytes unchanged.
func Generate(services []Service) (string, error) {
	if len(services) == 0 {
		return "", errors.New("at least one service is required")
	}
	var out strings.Builder
	out.WriteString("defaults\n    timeout connect 5s\n    timeout client 30m\n    timeout server 30m\n    retries 0\n")
	seen := make(map[string]bool)
	targets := make([]string, 0, len(services))
	for i, s := range services {
		listen, err := endpoint(s.Listen, true)
		if err != nil {
			return "", fmt.Errorf("service %d listener: %w", i+1, err)
		}
		target, hostHeader, tlsOptions, err := targetEndpoint(s.Target, s.Mode, s.CAFile)
		if err != nil {
			return "", fmt.Errorf("service %d target: %w", i+1, err)
		}
		if s.Mode != "http" && s.Mode != "tcp" {
			return "", fmt.Errorf("service %d: mode must be http or tcp", i+1)
		}
		if seen[listen] {
			return "", fmt.Errorf("service %d: duplicate listener", i+1)
		}
		seen[listen] = true
		targets = append(targets, target)
		fmt.Fprintf(&out, "frontend web_%d\n    mode %s\n    bind %s\n    default_backend target_%d\nbackend target_%d\n    mode %s\n", i, s.Mode, listen, i, i, s.Mode)
		if hostHeader != "" {
			fmt.Fprintf(&out, "    http-request set-header Host %s\n", hostHeader)
		}
		fmt.Fprintf(&out, "    server target %s%s\n", target, tlsOptions)
	}
	for i, target := range targets {
		if seen[target] {
			return "", fmt.Errorf("service %d: target conflicts with a listener", i+1)
		}
	}
	return out.String(), nil
}
