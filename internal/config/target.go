package config

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ValidateTargetURL is shared by CLI validation and inline editor feedback.
// A configured HTTPS DNS name is resolved only when connecting, never on save.
func ValidateTargetURL(raw string, publicListener bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("invalid target URL")
	}
	host := u.Hostname()
	if host == "" || strings.ContainsAny(host, " /\\%") {
		return nil, errors.New("invalid target host")
	}
	if p := u.Port(); p != "" {
		n, e := strconv.Atoi(p)
		if e != nil || n < 1 || n > 65535 {
			return nil, errors.New("invalid target port")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("invalid target port")
	}
	if u.Path != "" {
		if ValidatePath(u.EscapedPath()) != nil {
			return nil, errors.New("invalid target base path")
		}
	}
	ip := net.ParseIP(host)
	if ip == nil {
		if u.Scheme != "https" || !validDNSName(host) {
			return nil, errors.New("invalid or unauthorized target")
		}
	} else if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || (!ip.IsLoopback() && !ip.IsPrivate() && (!publicListener || u.Scheme != "https" || u.Port() == "")) {
		return nil, errors.New("invalid or unauthorized target")
	}
	return u, nil
}
func validDNSName(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	// Reject malformed numeric addresses instead of reinterpreting them as DNS.
	return strings.Trim(host, "0123456789.") != ""
}
