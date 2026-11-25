package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"decision-gateway/internal/config"
	"decision-gateway/internal/events"
	"decision-gateway/internal/routing"
)

type Gateway struct {
	mappings      []config.Mapping
	transport     *http.Transport
	apiTransport  *http.Transport
	slots         chan struct{}
	private       *config.Private
	observer      *events.Reporter
	decision      *config.Decision
	decisionSlots chan struct{}
}

// Observe attaches the optional management stream before serving requests.
func (g *Gateway) Observe(reporter *events.Reporter) { g.observer = reporter }

func New(c *config.Config) *Gateway {
	t := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 15 * time.Second}
	apiTransport := t.Clone()
	apiTransport.ResponseHeaderTimeout = 120 * time.Second
	// Avoid replaying POST requests on reused connections, including those with
	// idempotency headers, by opening a fresh connection for every request.
	t.DisableKeepAlives = true
	apiTransport.DisableKeepAlives = true
	return &Gateway{mappings: append([]config.Mapping(nil), c.Mappings...), transport: t, apiTransport: apiTransport, slots: make(chan struct{}, 16), private: c.Private, decision: c.Decision, decisionSlots: make(chan struct{}, 2)}
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	id := hex.EncodeToString(b[:])
	w.Header().Set("X-Request-ID", id)
	serverID := "-"
	status := 200
	defer func() {
		duration := time.Since(start)
		log.Printf("request_id=%s server_id=%s status=%d duration=%s", id, serverID, status, duration)
		if g.observer != nil {
			g.observer.Request(id, serverID, status, duration)
		}
	}()
	fail := func(code int, msg string) { status = code; http.Error(w, msg, code) }
	if g.private != nil {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(host)
		allowed := false
		for _, network := range g.private.Networks {
			if network.Contains(ip) {
				allowed = true
				break
			}
		}
		if err != nil || !allowed {
			fail(http.StatusForbidden, "forbidden")
			return
		}
		if !strings.EqualFold(r.Host, g.private.Host) {
			fail(http.StatusBadRequest, "bad request")
			return
		}
	}
	if err := config.ValidatePath(r.URL.EscapedPath()); err != nil || r.Host == "" {
		fail(400, "bad request")
		return
	}
	if r.Method == http.MethodConnect || r.Method == http.MethodTrace {
		fail(400, "bad request")
		return
	}
	explicitID := routing.Match(r.URL.Path, g.mappings)
	referredID := ""
	if explicitID == "" && !directBrowserNavigation(r) {
		referredID = webReferrerMapping(r, g.mappings)
	}
	if g.decision != nil && g.decision.Enabled {
		if r.URL.Path == "/__gateway/find" {
			status = g.serveDiscovery(w, r, true)
			return
		}
		// Browser address-bar navigation may use discovery even with a root web app;
		// its assets and same-origin app navigations continue using the fallback.
		if explicitID == "" && referredID == "" && browserNavigation(r) && (routing.Decide(r.URL.Path, g.mappings) == "" || directBrowserNavigation(r)) {
			status = g.serveDiscovery(w, r, false)
			return
		}
	}
	serverID = referredID
	if serverID == "" {
		serverID = routing.Decide(r.URL.Path, g.mappings)
	}
	if serverID == "" {
		serverID = "-"
		fail(404, "not found")
		return
	}
	var mapping *config.Mapping
	for i := range g.mappings {
		if g.mappings[i].ID == serverID {
			mapping = &g.mappings[i]
			break
		}
	}
	if mapping == nil || (mapping.Active != nil && !*mapping.Active) {
		fail(404, "not found")
		return
	}
	upgrade := r.Header.Get("Upgrade") != "" || strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
	websocket := upgrade && mapping.Type == "web" && r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") && headerHasToken(r.Header.Values("Connection"), "upgrade")
	if upgrade && !websocket {
		fail(http.StatusBadRequest, "bad request")
		return
	}
	if mapping.WebRoot && (r.URL.Path == mapping.Prefix || r.URL.Path == mapping.Prefix+"/") && (r.Method == "GET" || r.Method == "HEAD") {
		u := *r.URL
		u.Path, u.RawPath = "/", ""
		status = http.StatusTemporaryRedirect
		http.Redirect(w, r, u.String(), status)
		return
	}
	if mapping.Type == "web" && r.URL.Path == mapping.Prefix && (r.Method == "GET" || r.Method == "HEAD") {
		u := *r.URL
		u.Path += "/"
		u.RawPath = ""
		status = http.StatusPermanentRedirect
		http.Redirect(w, r, u.String(), status)
		return
	}
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	default:
		fail(http.StatusTooManyRequests, "too many requests")
		return
	}
	limit := int64(8 << 20)
	timeout := 60 * time.Second
	transport := g.transport
	if mapping.Type == "api" {
		limit = 1 << 20
		timeout = 15 * time.Minute
		transport = g.apiTransport
	}
	if websocket {
		timeout = 15 * time.Minute
	}
	if r.ContentLength > limit {
		fail(http.StatusRequestEntityTooLarge, "request too large")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	r = r.WithContext(ctx)
	target := mapping.Target
	publicPrefix := mapping.Prefix
	if referredID != "" || (mapping.WebRoot && !strings.HasPrefix(r.URL.Path, mapping.Prefix+"/") && r.URL.Path != mapping.Prefix) {
		publicPrefix = ""
	}
	suffix := strings.TrimPrefix(r.URL.Path, publicPrefix)
	rawSuffix := escapedSuffix(r.URL.EscapedPath(), len(publicPrefix))
	base := strings.TrimSuffix(target.Path, "/")
	rawBase := strings.TrimSuffix(target.EscapedPath(), "/")
	path := base + suffix
	rawPath := rawBase + rawSuffix
	if path == "" {
		path = "/"
		rawPath = "/"
	}
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			pr.Out.URL.Path = path
			pr.Out.URL.RawPath = rawPath
			pr.Out.Host = target.Host
			pr.Out.Header.Del("Forwarded")
			for k := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(k), "x-forwarded-") {
					pr.Out.Header.Del(k)
				}
			}
			if g.private != nil {
				clientIP, _, _ := net.SplitHostPort(pr.In.RemoteAddr)
				pr.Out.Header.Set("X-Forwarded-For", clientIP)
				pr.Out.Header.Set("X-Forwarded-Host", g.private.Host)
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
			}
			if mapping.Type == "api" {
				pr.Out.Header.Del("Cookie")
				pr.Out.Header.Del("Authorization")
				if mapping.APIKey != "" {
					pr.Out.Header.Set("Authorization", "Bearer "+mapping.APIKey)
				}
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			status = resp.StatusCode
			// An unmatched URL may later become a model discovery input. Avoid
			// caching the root application's HTML under that unrelated path.
			if mapping.WebRoot && publicPrefix == "" && strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
				resp.Header.Set("Cache-Control", "no-store")
			}
			if mapping.Type == "web" {
				return rewriteWebResponse(resp, mapping, g.private)
			}
			if len(resp.Header.Values("Location")) != 0 {
				return errors.New("redirects are not supported for API")
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			code := 502
			var tooLarge *http.MaxBytesError
			var netErr net.Error
			if errors.As(err, &tooLarge) {
				code = 413
			} else if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
				code = 504
			}
			status = code
			http.Error(w, http.StatusText(code), code)
		},
		FlushInterval: -1,
	}
	proxy.ServeHTTP(w, r)
}

func headerHasToken(values []string, token string) bool {
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func escapedSuffix(path string, decodedPrefixLen int) string {
	decoded := 0
	for i := 0; i < len(path); i++ {
		if decoded == decodedPrefixLen {
			return path[i:]
		}
		if path[i] == '%' {
			i += 2
		}
		decoded++
	}
	return ""
}
