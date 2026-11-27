package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

func CanonicalHost(host string) string { return strings.ToLower(strings.TrimSuffix(host, ".")) }
func ValidateWebHost(host, kind string) error {
	if host == "" {
		return nil
	}
	if kind == "api" || (kind != "" && kind != "web") || strings.ContainsAny(host, "/:?#@[]\\") || !validDNSName(host) {
		return errors.New("invalid web public host")
	}
	return nil
}
func RequestHostname(authority string) string {
	u, err := url.Parse("http://" + authority)
	if err != nil || u.User != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return CanonicalHost(u.Hostname())
}

// WebPublicOrigin uses only validated configuration, never request Host input.
func WebPublicOrigin(host, listen string, private *Private) string {
	scheme, port := "http", "4040"
	if private != nil {
		scheme = "https"
		u, _ := url.Parse(private.PublicOrigin)
		if u != nil {
			port = u.Port()
		}
	}
	if private == nil && listen != "" {
		if _, p, err := net.SplitHostPort(listen); err == nil {
			port = p
		}
	}
	authority := CanonicalHost(host)
	if port != "" && !(scheme == "https" && port == "443") && !(scheme == "http" && port == "80") {
		authority = net.JoinHostPort(authority, port)
	}
	return scheme + "://" + authority
}

// WebMappingIdentity covers the draft fields relevant to a web host, without
// carrying key references, credentials or configuration paths over HTTP.
func WebMappingIdentity(m Mapping) string {
	kind := m.Type
	if kind == "" {
		kind = "web"
	}
	value := struct {
		Prefix, Target, Entry, Host, Kind string
		Root, Active                      bool
	}{m.Prefix, m.TargetURL, m.EntryPath, CanonicalHost(m.PublicHost), kind, m.WebRoot, m.Active == nil || *m.Active}
	data, _ := json.Marshal(value)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
