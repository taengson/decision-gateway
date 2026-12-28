package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"decision-gateway/internal/config"
	"decision-gateway/internal/events"
	"decision-gateway/internal/routing"
)

type Gateway struct {
	listen        string
	hostMappings  map[string]int
	portMappings  map[int]int
	mappings      []config.Mapping
	pools         []config.ModelPool
	affinity      *affinityTable
	health        *modelHealthCache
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

func (g *Gateway) PoolAssignments() []PoolAssignment {
	return g.affinity.snapshot(g.pools)
}

func (g *Gateway) ResetPoolAssignments(prefix string) bool {
	for _, pool := range g.pools {
		if pool.Prefix == prefix {
			g.affinity.resetPool(prefix)
			return true
		}
	}
	return false
}

func New(c *config.Config) *Gateway {
	t := &http.Transport{Proxy: nil, DialContext: targetDialer().DialContext, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 15 * time.Second}
	apiTransport := t.Clone()
	apiTransport.ResponseHeaderTimeout = 120 * time.Second
	// Avoid replaying POST requests on reused connections, including those with
	// idempotency headers, by opening a fresh connection for every request.
	t.DisableKeepAlives = true
	apiTransport.DisableKeepAlives = true
	hosts := map[string]int{}
	ports := map[int]int{}
	for i, m := range c.Mappings {
		if m.PublicHost != "" {
			hosts[config.CanonicalHost(m.PublicHost)] = i
		}
		if m.LANWebPort != 0 && (m.Active == nil || *m.Active) {
			ports[m.LANWebPort] = i
		}
	}
	return &Gateway{listen: c.Listen, hostMappings: hosts, portMappings: ports, mappings: append([]config.Mapping(nil), c.Mappings...), pools: c.ModelPools, affinity: newAffinityTable(), health: newModelHealthCache(), transport: t, apiTransport: apiTransport, slots: make(chan struct{}, 16), private: c.Private, decision: c.Decision, decisionSlots: make(chan struct{}, 2)}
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
	hostIndex, hostScoped := g.hostMappings[config.RequestHostname(r.Host)]
	portScoped := false
	if addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if _, port, err := net.SplitHostPort(addr.String()); err == nil {
			if p, err := strconv.Atoi(port); err == nil {
				if index, found := g.portMappings[p]; found {
					hostIndex, hostScoped, portScoped = index, true, true
				}
			}
		}
	}
	if portScoped {
		listenHost, _, _ := net.SplitHostPort(g.listen)
		if config.RequestHostname(r.Host) != config.CanonicalHost(listenHost) {
			http.Error(w, "unknown gateway host", http.StatusMisdirectedRequest)
			return
		}
	}
	diagnosticRequest := hostScoped && r.URL.Path == "/__gateway/host-check" && (r.Method == "GET" || r.Method == "HEAD")
	clientContext := r.Context()
	observation := events.Telemetry{Method: normalizedMethod(r.Method), Kind: "pending", Started: start.UTC(), Source: "gateway"}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if ip, err := netip.ParseAddr(host); err == nil {
			observation.ClientIP = ip.WithZone("").Unmap().String()
		}
	}
	trace := &requestTrace{}
	if g.observer != nil && !diagnosticRequest {
		g.observer.Start(id, observation)
	}
	defer func() {
		panicked := recover()
		if panicked != nil {
			observation.Outcome = "failed"
			observation.ErrorCode = "transfer_failure"
			observation.Stage = "transfer"
		}
		if clientContext.Err() != nil {
			observation.Outcome = "canceled"
			observation.ErrorCode = "client_canceled"
			observation.Stage = "client"
		}
		if observation.Outcome == "" {
			observation.Outcome = "completed"
		}
		if observation.Kind == "pending" {
			observation.Kind = "http"
		}
		trace.times(&observation)
		duration := time.Since(start)
		log.Printf("request_id=%s server_id=%s status=%d duration=%s", id, serverID, status, duration)
		if g.observer != nil && !diagnosticRequest {
			g.observer.End(id, serverID, status, duration, observation)
		}
		if panicked != nil {
			panic(panicked)
		}
	}()
	fail := func(code int, msg string) {
		status = code
		observation.Outcome = "failed"
		observation.Stage = "gateway"
		switch code {
		case 400, 421:
			observation.ErrorCode = "invalid_request"
		case 403:
			observation.ErrorCode = "access_denied"
		case 404:
			observation.ErrorCode = "unregistered_path"
		case 429:
			observation.ErrorCode = "concurrency_limit"
		case 413:
			observation.ErrorCode = "size_limit"
		}
		http.Error(w, msg, code)
	}
	failAnthropic := func(code int, kind, msg string) {
		status = code
		observation.Outcome = "failed"
		observation.Stage = "gateway"
		observation.ErrorCode = "invalid_request"
		writeAnthropicError(w, code, kind, msg)
	}
	if len(g.hostMappings) > 0 && !hostScoped && g.private == nil {
		host := config.RequestHostname(r.Host)
		listenHost, _, _ := net.SplitHostPort(g.listen)
		if host != "localhost" && host != "127.0.0.1" && host != "::1" && host != config.CanonicalHost(listenHost) {
			fail(http.StatusMisdirectedRequest, "unknown gateway host")
			return
		}
	}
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
		if !strings.EqualFold(r.Host, g.private.Host) && !hostScoped {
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
	poolRequest := false
	if !hostScoped {
		for _, pool := range g.pools {
			if r.URL.Path != pool.Prefix && !strings.HasPrefix(r.URL.Path, pool.Prefix+"/") {
				continue
			}
			if r.Method == http.MethodGet && (r.URL.Path == pool.Prefix+"/v1/models" || r.URL.Path == pool.Prefix+"/models") {
				models := []map[string]string{{"id": "auto", "object": "model", "owned_by": "decision-gateway"}}
				for _, candidate := range pool.Candidates {
					models = append(models, map[string]string{"id": candidate.Alias, "object": "model", "owned_by": "decision-gateway"})
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": models})
				return
			}
			if !modelRequest(r, pool.Prefix) {
				fail(404, "not found")
				return
			}
			select {
			case g.slots <- struct{}{}:
				defer func() { <-g.slots }()
			default:
				fail(429, "too many requests")
				return
			}
			if r.ContentLength > 1<<20 {
				fail(413, "request too large")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			aliases := make([]config.ModelAlias, 0, len(pool.Candidates)+1)
			for _, candidate := range pool.Candidates {
				for _, m := range g.mappings {
					if m.Prefix == candidate.Service {
						for _, a := range m.ModelAliases {
							if a.Alias == candidate.Alias {
								aliases = append(aliases, a)
							}
						}
					}
				}
			}
			if len(aliases) != len(pool.Candidates) || len(aliases) == 0 {
				fail(500, "invalid model pool")
				return
			}
			aliases = append(aliases, config.ModelAlias{Alias: "auto", Model: aliases[0].Model})
			requested, err := rewriteModelAlias(r, pool.Prefix, aliases)
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					fail(413, "request too large")
				} else {
					fail(400, err.Error())
				}
				return
			}
			chosen := 0
			if requested == "auto" {
				g.affinity.sweep(g.pools)
				available := g.availablePoolCandidates(pool)
				var loads []CandidateLoad
				if pool.SelectionMethod != config.ModelPoolSelectionRoundRobin {
					loads = g.poolLoads(pool, available)
				}
				index, release, selectErr := g.affinity.acquireWithLoads(pool, observation.ClientIP, available, loads)
				if selectErr != nil {
					fail(http.StatusServiceUnavailable, selectErr.Error())
					return
				}
				defer release()
				chosen = index
				if chosen != 0 {
					_, err = rewriteModelAlias(r, pool.Prefix, []config.ModelAlias{{Alias: aliases[0].Model, Model: aliases[chosen].Model}})
					if err != nil {
						fail(http.StatusBadRequest, "invalid model request")
						return
					}
				}
			} else {
				for i, c := range pool.Candidates {
					if c.Alias == requested {
						chosen = i
						break
					}
				}
			}
			candidate := pool.Candidates[chosen]
			observation.ModelAlias, observation.Model = requested, aliases[chosen].Model
			w.Header().Set("X-Decision-Gateway-Model", candidate.Alias)
			w.Header().Set("X-Decision-Gateway-Service", candidate.Service)
			r.URL.RawPath = candidate.Service + escapedSuffix(r.URL.EscapedPath(), len(pool.Prefix))
			r.URL.Path = candidate.Service + strings.TrimPrefix(r.URL.Path, pool.Prefix)
			poolRequest = true
			break
		}
	}
	explicitID := routing.Match(r.URL.Path, g.mappings)
	referredID := ""
	if explicitID == "" && !directBrowserNavigation(r) {
		referredID = webReferrerMapping(r, g.mappings)
	}
	if !hostScoped && g.decision != nil && g.decision.Enabled {
		if r.URL.Path == "/__gateway/find" {
			status = g.serveDiscovery(w, r, true)
			discoveryOutcome(&observation, status)
			return
		}
		// Browser address-bar navigation may use discovery even with a root web app;
		// its assets and same-origin app navigations continue using the fallback.
		if explicitID == "" && referredID == "" && browserNavigation(r) && (routing.Decide(r.URL.Path, g.mappings) == "" || directBrowserNavigation(r)) {
			status = g.serveDiscovery(w, r, false)
			discoveryOutcome(&observation, status)
			return
		}
	}
	serverID = referredID
	if hostScoped {
		serverID = g.mappings[hostIndex].ID
	}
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
	// HTTPS-enabled services must not be proxied through another HTTP entry point.
	if mapping.HTTPS != nil && (!portScoped || r.TLS == nil) {
		if r.Method != "GET" && r.Method != "HEAD" {
			fail(http.StatusConflict, "use the HTTPS service address")
			return
		}
		u := *r.URL
		u.Scheme, u.Host, u.User = "", "", nil
		if !hostScoped && (u.Path == mapping.Prefix || strings.HasPrefix(u.Path, mapping.Prefix+"/")) {
			u.RawPath = escapedSuffix(u.EscapedPath(), len(mapping.Prefix))
			u.Path = strings.TrimPrefix(u.Path, mapping.Prefix)
		}
		if u.Path == "" {
			u.Path, u.RawPath = "/", ""
		}
		host, _, _ := net.SplitHostPort(g.listen)
		status = http.StatusTemporaryRedirect
		http.Redirect(w, r, "https://"+net.JoinHostPort(host, strconv.Itoa(mapping.LANWebPort))+u.String(), status)
		return
	}
	if hostScoped && r.URL.Path == "/__gateway/host-check" && (r.Method == "GET" || r.Method == "HEAD") {
		status = 200
		w.Header().Set("X-Decision-Gateway-Service", mapping.ID)
		w.Header().Set("X-Decision-Gateway-Mapping", config.WebMappingIdentity(*mapping))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(200)
		return
	}
	if hostScoped {
		scoped := *mapping
		scoped.WebRoot = true
		mapping = &scoped
		referredID = ""
	} else if mapping.PublicHost != "" || mapping.LANWebPort != 0 {
		if r.Method != "GET" && r.Method != "HEAD" {
			fail(http.StatusConflict, "use the service-specific gateway address")
			return
		}
		u := *r.URL
		u.Scheme, u.Host, u.User = "", "", nil
		u.Scheme = ""
		u.Host = ""
		u.User = nil
		suffix := strings.TrimPrefix(r.URL.Path, mapping.Prefix)
		rawSuffix := r.URL.EscapedPath()
		if r.URL.Path == mapping.Prefix || strings.HasPrefix(r.URL.Path, mapping.Prefix+"/") {
			rawSuffix = escapedSuffix(r.URL.EscapedPath(), len(mapping.Prefix))
		}
		if suffix == "" {
			suffix = "/"
			rawSuffix = "/"
		}
		u.Path, u.RawPath = suffix, rawSuffix
		status = http.StatusTemporaryRedirect
		origin := config.WebPublicOrigin(mapping.PublicHost, g.listen, g.private)
		if mapping.LANWebPort != 0 {
			host, _, _ := net.SplitHostPort(g.listen)
			scheme := "http"
			if mapping.HTTPS != nil {
				scheme = "https"
			}
			origin = scheme + "://" + net.JoinHostPort(host, strconv.Itoa(mapping.LANWebPort))
		}
		http.Redirect(w, r, origin+u.String(), status)
		return
	}
	if g.observer != nil {
		g.observer.Update(id, serverID, observation)
	}
	upgrade := r.Header.Get("Upgrade") != "" || strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
	websocket := upgrade && mapping.Type == "web" && r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") && headerHasToken(r.Header.Values("Connection"), "upgrade")
	if upgrade && !websocket {
		fail(http.StatusBadRequest, "bad request")
		return
	}
	if !hostScoped && mapping.WebRoot && (r.URL.Path == mapping.Prefix || r.URL.Path == mapping.Prefix+"/") && (r.Method == "GET" || r.Method == "HEAD") {
		u := *r.URL
		u.Scheme, u.Host, u.User = "", "", nil
		u.Path, u.RawPath = "/", ""
		if mapping.EntryPath != "" {
			e, _ := url.Parse(mapping.EntryPath)
			u.Path, u.RawPath = e.Path, e.RawPath
		}
		status = http.StatusTemporaryRedirect
		http.Redirect(w, r, u.String(), status)
		return
	}
	if mapping.Type == "web" && mapping.EntryPath != "" && mapping.EntryPath != "/" && ((mapping.WebRoot && r.URL.Path == "/") || (!mapping.WebRoot && (r.URL.Path == mapping.Prefix || r.URL.Path == mapping.Prefix+"/"))) && (r.Method == "GET" || r.Method == "HEAD") {
		u := *r.URL
		u.Scheme, u.Host, u.User = "", "", nil
		e, _ := url.Parse(mapping.EntryPath)
		prefix := mapping.Prefix
		if mapping.WebRoot {
			prefix = ""
		}
		u.Path, u.RawPath = prefix+e.Path, prefix+e.EscapedPath()
		status = http.StatusTemporaryRedirect
		http.Redirect(w, r, u.String(), status)
		return
	}
	if mapping.Type == "web" && r.URL.Path == mapping.Prefix && (r.Method == "GET" || r.Method == "HEAD") {
		u := *r.URL
		u.Scheme, u.Host, u.User = "", "", nil
		u.Path += "/"
		u.RawPath = ""
		status = http.StatusPermanentRedirect
		http.Redirect(w, r, u.String(), status)
		return
	}
	if mapping.Type == "api" && len(mapping.ModelAliases) > 0 && r.Method == http.MethodGet && (r.URL.Path == mapping.Prefix+"/v1/models" || r.URL.Path == mapping.Prefix+"/models") {
		models := make([]map[string]string, 0, len(mapping.ModelAliases))
		for _, alias := range mapping.ModelAliases {
			models = append(models, map[string]string{"id": alias.Alias, "object": "model", "owned_by": "decision-gateway"})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": models})
		return
	}
	if !poolRequest {
		select {
		case g.slots <- struct{}{}:
			defer func() { <-g.slots }()
		default:
			fail(http.StatusTooManyRequests, "too many requests")
			return
		}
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
	protocol := apiProtocolUnknown
	anthropicModel := ""
	anthropicStream := false
	if mapping.Type == "api" {
		protocol = classifyAPIProtocol(r.Method, r.URL.Path, mapping.Prefix)
		if protocol == apiProtocolAnthropicCountTokens {
			failAnthropic(http.StatusMethodNotAllowed, "not_implemented", "Anthropic token counting is not supported")
			return
		}
		if protocol == apiProtocolAnthropicMessages {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					failAnthropic(http.StatusRequestEntityTooLarge, "invalid_request_error", "request too large")
				} else {
					failAnthropic(http.StatusBadRequest, "invalid_request_error", "invalid Anthropic request")
				}
				return
			}
			aliases := mapping.ModelAliases
			if poolRequest {
				aliases = nil
			}
			converted, alias, model, stream, err := anthropicToOpenAIRequest(data, aliases)
			clear(data)
			if err != nil {
				failAnthropic(http.StatusBadRequest, "invalid_request_error", err.Error())
				return
			}
			anthropicModel, anthropicStream = model, stream
			observation.ModelAlias, observation.Model = alias, model
			r.Body = io.NopCloser(bytes.NewReader(converted))
			r.ContentLength = int64(len(converted))
			r.TransferEncoding = nil
			defer clear(converted)
		} else if !poolRequest {
			alias, err := rewriteModelAlias(r, mapping.Prefix, mapping.ModelAliases)
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					fail(http.StatusRequestEntityTooLarge, "request too large")
				} else {
					fail(http.StatusBadRequest, err.Error())
				}
				return
			} else {
				observation.ModelAlias = alias
				for _, item := range mapping.ModelAliases {
					if item.Alias == alias {
						observation.Model = item.Model
						break
					}
				}
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	r = r.WithContext(ctx)
	target := mapping.Target
	publicPrefix := mapping.Prefix
	if hostScoped || referredID != "" || (mapping.WebRoot && !strings.HasPrefix(r.URL.Path, mapping.Prefix+"/") && r.URL.Path != mapping.Prefix) {
		publicPrefix = ""
	}
	suffix := strings.TrimPrefix(r.URL.Path, publicPrefix)
	rawSuffix := escapedSuffix(r.URL.EscapedPath(), len(publicPrefix))
	base := strings.TrimSuffix(target.Path, "/")
	rawBase := strings.TrimSuffix(target.EscapedPath(), "/")
	path := base + suffix
	rawPath := rawBase + rawSuffix
	if protocol == apiProtocolAnthropicMessages {
		endpoint := "/v1/chat/completions"
		if strings.HasSuffix(strings.TrimSuffix(target.Path, "/"), "/v1") {
			endpoint = "/chat/completions"
		}
		path = base + endpoint
		rawPath = rawBase + endpoint
	}
	if path == "" {
		path = "/"
		rawPath = "/"
	}
	trace.start = time.Now()
	if g.observer != nil {
		r = r.WithContext(httptrace.WithClientTrace(r.Context(), trace.client()))
	}
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			pr.Out.URL.Path = path
			pr.Out.URL.RawPath = rawPath
			if protocol == apiProtocolAnthropicMessages {
				pr.Out.URL.RawQuery = ""
			}
			pr.Out.Host = target.Host
			if mapping.Type == "web" && mapping.RewriteOrigin {
				rewriteWebRequestOrigin(pr.In, pr.Out, target, publicPrefix)
			}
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
			if hostScoped {
				origin, _ := url.Parse(config.WebPublicOrigin(mapping.PublicHost, g.listen, g.private))
				if portScoped {
					host, _, _ := net.SplitHostPort(g.listen)
					scheme := "http"
					if mapping.HTTPS != nil {
						scheme = "https"
					}
					origin = &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(mapping.LANWebPort))}
				}
				clientIP, _, _ := net.SplitHostPort(pr.In.RemoteAddr)
				pr.Out.Header.Set("X-Forwarded-For", clientIP)
				pr.Out.Header.Set("X-Forwarded-Host", origin.Host)
				pr.Out.Header.Set("X-Forwarded-Proto", origin.Scheme)
			}
			if mapping.Type == "api" {
				pr.Out.Header.Del("Cookie")
				pr.Out.Header.Del("Authorization")
				if protocol == apiProtocolAnthropicMessages {
					pr.Out.Header.Del("x-api-key")
					pr.Out.Header.Del("anthropic-version")
					pr.Out.Header.Del("anthropic-beta")
				}
				if mapping.APIKey != "" {
					pr.Out.Header.Set("Authorization", "Bearer "+mapping.APIKey)
				}
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if poolRequest {
				resp.Header.Del("X-Decision-Gateway-Model")
				resp.Header.Del("X-Decision-Gateway-Service")
			}
			status = resp.StatusCode
			observation.Source = "upstream"
			observation.Kind = "http"
			if websocket && status == 101 {
				observation.Kind = "websocket"
			} else if strings.EqualFold(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]), "text/event-stream") {
				observation.Kind = "sse"
			}
			if status >= 400 {
				observation.Outcome = "failed"
				observation.Stage = "response"
				if status >= 500 {
					observation.ErrorCode = "upstream_5xx"
				} else {
					observation.ErrorCode = "upstream_4xx"
				}
			}
			if protocol == apiProtocolAnthropicMessages {
				if status >= 400 {
					body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
					if readErr == nil {
						message := strings.TrimSpace(string(body))
						if message == "" {
							message = http.StatusText(status)
						}
						encoded, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": "api_error", "message": message}})
						replaceResponseBody(resp, encoded, "application/json")
					}
				} else if strings.EqualFold(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]), "text/event-stream") {
					resp.Body = anthropicSSEBody(resp.Body, anthropicModel)
					resp.Header.Set("Content-Type", "text/event-stream")
					resp.Header.Del("Content-Length")
					resp.ContentLength = -1
				} else {
					body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
					if readErr != nil {
						return readErr
					}
					encoded, transformErr := openAIToAnthropicResponse(body)
					clear(body)
					if transformErr != nil {
						return transformErr
					}
					replaceResponseBody(resp, encoded, "application/json")
				}
				if anthropicStream && status < 400 && !strings.EqualFold(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]), "text/event-stream") {
					return fmt.Errorf("upstream did not return an Anthropic-compatible stream")
				}
			}
			if g.observer != nil {
				g.observer.Update(id, serverID, observation)
			}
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
			contentType := resp.Header.Get("Content-Type")
			if strings.Contains(strings.ToLower(contentType), "json") || strings.EqualFold(strings.TrimSpace(strings.Split(contentType, ";")[0]), "text/event-stream") {
				resp.Body = &usageBody{ReadCloser: resp.Body, contentType: contentType, onUsage: func(usage responseUsage) {
					if usage.Model != "" {
						observation.Model = usage.Model
					}
					if usage.Known {
						observation.UsageKnown = true
						observation.InputTokens = usage.InputTokens
						observation.OutputTokens = usage.OutputTokens
						observation.TotalTokens = usage.TotalTokens
					}
				}}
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
			observation.Source = "gateway"
			observation.Outcome = "failed"
			observation.ErrorCode, observation.Stage = trace.failure(err, clientContext)
			if observation.ErrorCode == "client_canceled" {
				observation.Outcome = "canceled"
				status = 0
				return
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
