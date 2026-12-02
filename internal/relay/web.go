package relay

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"decision-gateway/internal/config"
)

func within(path, prefix string) bool {
	return prefix == "" || prefix == "/" || path == prefix || strings.HasPrefix(path, prefix+"/")
}

// rewriteWebRequestOrigin translates a browser's same-origin request along with
// the upstream Host. Never turn an unrelated or opaque origin into a trusted one.
func rewriteWebRequestOrigin(in, out *http.Request, target *url.URL, publicPrefix string) {
	scheme := "http"
	if in.TLS != nil {
		scheme = "https"
	}
	sameOrigin := func(u *url.URL) bool {
		return u != nil && u.User == nil && u.Opaque == "" && strings.EqualFold(u.Scheme, scheme) && strings.EqualFold(u.Host, in.Host)
	}
	origins := in.Header.Values("Origin")
	if len(origins) > 0 {
		if len(origins) != 1 {
			return
		}
		origin, err := url.Parse(origins[0])
		if err != nil || !sameOrigin(origin) || origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
			return
		}
		out.Header.Set("Origin", target.Scheme+"://"+target.Host)
	}
	refs := in.Header.Values("Referer")
	if len(refs) != 1 {
		return
	}
	ref, err := url.Parse(refs[0])
	if err != nil || !sameOrigin(ref) || validateReferrerPath(ref) != nil {
		return
	}
	if publicPrefix != "" && !within(ref.Path, publicPrefix) {
		return
	}
	rawPath := ref.EscapedPath()
	ref.Scheme, ref.Host = target.Scheme, target.Host
	ref.Path = strings.TrimSuffix(target.Path, "/") + strings.TrimPrefix(ref.Path, publicPrefix)
	ref.RawPath = strings.TrimSuffix(target.EscapedPath(), "/") + strings.TrimPrefix(rawPath, publicPrefix)
	if ref.Path == "" {
		ref.Path, ref.RawPath = "/", ""
	}
	ref.Fragment, ref.RawFragment = "", ""
	out.Header.Set("Referer", ref.String())
}

func validateReferrerPath(ref *url.URL) error {
	path := ref.EscapedPath()
	if path == "" {
		path = "/"
	}
	return config.ValidatePath(path)
}

// webReferrerMapping routes root-relative browser requests from a registered
// web page back to that web service. Explicit registered request paths retain
// priority; callers must not use this as authentication or a session binding.
func webReferrerMapping(r *http.Request, mappings []config.Mapping) string {
	if r.URL.Path == "/" {
		return ""
	}
	ref, err := url.Parse(r.Referer())
	if err != nil || ref == nil || ref.User != nil || ref.Host == "" || !strings.EqualFold(ref.Host, r.Host) {
		return ""
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if !strings.EqualFold(ref.Scheme, scheme) || config.ValidatePath(ref.EscapedPath()) != nil {
		return ""
	}
	for _, m := range mappings {
		if m.Type == "web" && !m.WebRoot && (m.Active == nil || *m.Active) && (ref.Path == m.Prefix || strings.HasPrefix(ref.Path, m.Prefix+"/")) {
			return m.ID
		}
	}
	return ""
}

func rewriteWebResponse(resp *http.Response, m *config.Mapping, private *config.Private) error {
	publicPrefix := m.Prefix
	if m.WebRoot {
		publicPrefix = ""
	}
	locations := resp.Header.Values("Location")
	if len(locations) > 1 {
		return errors.New("invalid redirect")
	}
	if len(locations) == 1 {
		ref, err := url.Parse(locations[0])
		if err != nil || ref.User != nil || ref.Opaque != "" {
			return errors.New("invalid redirect")
		}
		if ref.Path != "" {
			path := ref.EscapedPath()
			if !strings.HasPrefix(path, "/") {
				path = "/" + path
			}
			if config.ValidatePath(path) != nil {
				return errors.New("invalid redirect")
			}
		}
		dest := resp.Request.URL.ResolveReference(ref)
		if config.ValidatePath(dest.EscapedPath()) != nil {
			return errors.New("invalid redirect")
		}
		base := strings.TrimSuffix(m.Target.EscapedPath(), "/")
		var publicPath string
		if strings.EqualFold(dest.Scheme, m.Target.Scheme) && strings.EqualFold(dest.Host, m.Target.Host) && within(dest.EscapedPath(), base) {
			publicPath = publicPrefix + strings.TrimPrefix(dest.EscapedPath(), base)
			if publicPath == "" {
				publicPath = "/"
			}
		} else if private != nil && strings.EqualFold(dest.Scheme, "https") && strings.EqualFold(dest.Host, private.Host) && within(dest.EscapedPath(), m.Prefix) {
			publicPath = dest.EscapedPath()
		} else {
			return errors.New("invalid redirect")
		}
		if dest.ForceQuery || dest.RawQuery != "" {
			publicPath += "?" + dest.RawQuery
		}
		if dest.Fragment != "" {
			publicPath += "#" + dest.EscapedFragment()
		}
		resp.Header.Set("Location", publicPath)
	}
	cookies := resp.Header.Values("Set-Cookie")
	resp.Header.Del("Set-Cookie")
	for _, raw := range cookies {
		if rewritten, ok := rewriteCookie(raw, resp.Request.URL.Path, m); ok {
			resp.Header.Add("Set-Cookie", rewritten)
		}
	}
	return nil
}

func rewriteCookie(raw, requestPath string, m *config.Mapping) (string, bool) {
	parsed := (&http.Response{Header: http.Header{"Set-Cookie": []string{raw}}}).Cookies()
	if len(parsed) != 1 || parsed[0].Valid() != nil || strings.HasPrefix(parsed[0].Name, "__Host-") {
		return "", false
	}
	cookie := parsed[0]
	parts := strings.Split(raw, ";")
	domains, paths := 0, 0
	for _, part := range parts[1:] {
		name, _, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch strings.ToLower(name) {
		case "domain":
			domains++
		case "path":
			paths++
		}
	}
	if domains > 1 || paths > 1 {
		return "", false
	}
	path := cookie.Path
	if path == "" {
		path = "/"
		if i := strings.LastIndex(requestPath, "/"); i > 0 {
			path = requestPath[:i]
		}
	}
	if config.ValidatePath(path) != nil || strings.Contains(path, "%") {
		return "", false
	}
	base := strings.TrimSuffix(m.Target.Path, "/")
	publicPrefix := m.Prefix
	if m.WebRoot {
		publicPrefix = ""
	}
	switch {
	case publicPrefix != "" && within(path, publicPrefix):
	case path == "/":
		path = publicPrefix + "/"
		if publicPrefix != "" {
			path = publicPrefix
		}
	case within(path, base):
		path = publicPrefix + strings.TrimPrefix(path, base)
		if path == "" {
			path = "/"
		}
	default:
		return "", false
	}
	out := []string{strings.TrimSpace(parts[0])}
	for _, part := range parts[1:] {
		name, _, _ := strings.Cut(strings.TrimSpace(part), "=")
		if strings.EqualFold(name, "domain") || strings.EqualFold(name, "path") {
			continue
		}
		out = append(out, strings.TrimSpace(part))
	}
	out = append(out, "Path="+path)
	return strings.Join(out, "; "), true
}
