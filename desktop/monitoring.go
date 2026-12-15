package desktop

import (
	"math"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
)

// Live observations keep a bounded one-hour window. Longer queries use the
// completed-request disk store in stored_monitoring.go.
const monitorWindow = time.Hour
const detailLimit = 5000
const bucketLimit = 20000

type MonitorQuery struct {
	Until   time.Time      `json:"until,omitempty"`
	Before  *MonitorCursor `json:"before,omitempty"`
	Client  string         `json:"client"`
	Error   string         `json:"error"`
	Minute  int64          `json:"minute"`
	Minutes int            `json:"minutes"`
	Service string         `json:"service"`
	Outcome string         `json:"outcome"`
	Kind    string         `json:"kind"`
	Offset  int            `json:"offset"`
}
type MonitorRecord struct {
	Event
	Prefix        string `json:"prefix"`
	ConfigVersion string `json:"config_version"`
}
type monitorService struct {
	ID      string `json:"id"`
	Prefix  string `json:"prefix"`
	Enabled bool   `json:"enabled"`
}
type monitorHistogram [96]uint64

func (h *monitorHistogram) add(ns int64) {
	i := 0
	if ns > 100000 {
		i = int(math.Ceil(math.Log(float64(ns)/100000) / math.Log(1.2)))
	}
	if i >= len(h) {
		i = len(h) - 1
	}
	h[i]++
}
func (h *monitorHistogram) merge(other monitorHistogram) {
	for i, n := range other {
		h[i] += n
	}
}
func (h monitorHistogram) percentile(p float64) *float64 {
	var total uint64
	for _, n := range h {
		total += n
	}
	if total == 0 {
		return nil
	}
	target := uint64(math.Ceil(float64(total) * p))
	var count uint64
	for i, n := range h {
		count += n
		if count >= target {
			if i == len(h)-1 {
				return nil
			}
			v := .1 * math.Pow(1.2, float64(i))
			return &v
		}
	}
	return nil
}

type monitorKey struct {
	Minute                                               int64
	Service, Prefix, Kind, Outcome, Error, Client, Model string
}
type monitorBucket struct {
	Incoming, Ended, Known, Errors4, Errors5              uint64
	UsageRequests, InputTokens, OutputTokens, TotalTokens uint64
	Hist                                                  monitorHistogram
}
type MonitorMetric struct {
	Incoming      uint64   `json:"incoming"`
	Ended         uint64   `json:"ended"`
	Known         uint64   `json:"known"`
	Errors4       uint64   `json:"errors4"`
	Errors5       uint64   `json:"errors5"`
	P50           *float64 `json:"p50_ms"`
	P95           *float64 `json:"p95_ms"`
	Active        int64    `json:"active"`
	UsageRequests uint64   `json:"usage_requests"`
	InputTokens   uint64   `json:"input_tokens"`
	OutputTokens  uint64   `json:"output_tokens"`
	TotalTokens   uint64   `json:"total_tokens"`
	histogram     monitorHistogram
}

func (m *MonitorMetric) add(b monitorBucket) {
	m.Incoming += b.Incoming
	m.Ended += b.Ended
	m.Known += b.Known
	m.Errors4 += b.Errors4
	m.Errors5 += b.Errors5
	m.UsageRequests += b.UsageRequests
	m.InputTokens += b.InputTokens
	m.OutputTokens += b.OutputTokens
	m.TotalTokens += b.TotalTokens
	m.histogram.merge(b.Hist)
}
func (m *MonitorMetric) finish() {
	m.P50 = m.histogram.percentile(.5)
	m.P95 = m.histogram.percentile(.95)
}

type MonitorService struct {
	monitorService
	MonitorMetric
	Last *time.Time `json:"last"`
}
type MonitorPoint struct {
	Time     time.Time `json:"time"`
	Observed bool      `json:"observed"`
	MonitorMetric
}
type MonitorError struct {
	Code  string `json:"code"`
	Count uint64 `json:"count"`
}
type MonitorClient struct {
	IP string `json:"ip"`
	MonitorMetric
	Models []MonitorModelUsage `json:"models"`
	Last   *time.Time          `json:"last"`
}
type MonitorModelUsage struct {
	Model         string `json:"model"`
	UsageRequests uint64 `json:"usage_requests"`
	InputTokens   uint64 `json:"input_tokens"`
	OutputTokens  uint64 `json:"output_tokens"`
	TotalTokens   uint64 `json:"total_tokens"`
}
type MonitorView struct {
	Stored         bool             `json:"stored"`
	BucketMinutes  int              `json:"bucket_minutes"`
	NextCursor     *MonitorCursor   `json:"next_cursor,omitempty"`
	StorageError   string           `json:"storage_error,omitempty"`
	Until          time.Time        `json:"until"`
	Observed       bool             `json:"observed"`
	Now            time.Time        `json:"now"`
	Since          time.Time        `json:"since"`
	CollectedSince *time.Time       `json:"collected_since"`
	Running        bool             `json:"running"`
	Supported      bool             `json:"supported"`
	Incomplete     bool             `json:"incomplete"`
	Dropped        uint64           `json:"dropped_events"`
	CurrentActive  int64            `json:"current_active"`
	Metrics        MonitorMetric    `json:"metrics"`
	Catalog        []monitorService `json:"catalog"`
	Services       []MonitorService `json:"services"`
	Clients        []MonitorClient  `json:"clients"`
	Points         []MonitorPoint   `json:"points"`
	Errors         []MonitorError   `json:"errors"`
	Records        []MonitorRecord  `json:"records"`
	DetailCount    int              `json:"detail_count"`
	DetailLimited  bool             `json:"detail_limited"`
}
type requestMonitor struct {
	mu                             sync.Mutex
	started                        time.Time
	run                            string
	running, supported, incomplete bool
	dropped                        uint64
	currentActive                  int64
	services                       map[string]monitorService
	buckets                        map[monitorKey]monitorBucket
	observed                       map[int64]bool
	active                         map[string]MonitorRecord
	details                        []MonitorRecord
	detailLimited                  bool
	lastTrim                       int64
	gaps                           map[int64]bool
	lastDropped                    uint64
	heartbeat                      time.Time
}

func newRequestMonitor() *requestMonitor {
	return &requestMonitor{gaps: map[int64]bool{}, services: map[string]monitorService{}, buckets: map[monitorKey]monitorBucket{}, observed: map[int64]bool{}, active: map[string]MonitorRecord{}}
}
func (m *requestMonitor) begin(run string, v *version, services map[string]monitorService, eventVersion int, t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started.IsZero() {
		m.started = t
	}
	m.lastDropped = 0
	m.heartbeat = time.Time{}
	m.run = run
	m.running = true
	m.supported = eventVersion == 2
	m.currentActive = 0
	m.services = make(map[string]monitorService)
	for id, s := range services {
		m.services[id] = s
	}
	m.services["-"] = monitorService{ID: "-", Prefix: "Gateway / 서비스 미지정", Enabled: true}
	if m.supported {
		m.observed[t.Unix()/60] = true
	}
}
func (m *requestMonitor) gap(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.markGap(t)
}
func (m *requestMonitor) markGap(t time.Time) { m.incomplete = true; m.gaps[t.Unix()/60] = true }
func (m *requestMonitor) snapshot(e Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.Dropped > m.lastDropped {
		m.markGap(e.Time)
		m.dropped += e.Dropped - m.lastDropped
	}
	m.lastDropped = e.Dropped
	if !m.heartbeat.IsZero() && e.Time.Sub(m.heartbeat) > 3*time.Second {
		first := m.heartbeat.Unix() / 60
		if min := e.Time.Add(-monitorWindow).Unix() / 60; first < min {
			first = min
		}
		for minute := first; minute <= e.Time.Unix()/60; minute++ {
			m.gaps[minute] = true
		}
	}
	m.heartbeat = e.Time

	if e.Active == 0 {
		for key, r := range m.active {
			r.Type = "request_end"
			r.Time = e.Time
			r.Status = 0
			r.Outcome = "interrupted"
			r.ErrorCode = "observation_gap"
			r.Stage = "gateway"
			r.Duration = 0
			m.addEnd(r)
			delete(m.active, key)
			m.markGap(e.Time)
		}
	}
	m.currentActive = e.Active
	m.observed[e.Time.Unix()/60] = true
	m.trim(e.Time)
}
func keyFor(r MonitorRecord, t time.Time) monitorKey {
	return monitorKey{Minute: t.Unix() / 60, Service: r.ServerID, Prefix: r.Prefix, Kind: r.Kind, Outcome: r.Outcome, Error: r.ErrorCode, Client: r.ClientIP, Model: r.Model}
}
func clientKey(ip string) string {
	if ip == "" {
		return "unknown"
	}
	return ip
}
func (m *requestMonitor) incoming(r MonitorRecord, delta int) {
	k := keyFor(r, r.Started)
	k.Outcome = ""
	k.Error = ""
	b := m.buckets[k]
	if delta > 0 {
		b.Incoming++
	} else if b.Incoming > 0 {
		b.Incoming--
	}
	if b.Incoming == 0 && b.Ended == 0 {
		delete(m.buckets, k)
	} else {
		m.buckets[k] = b
	}
}
func (m *requestMonitor) observe(e Event, v *version, services map[string]monitorService) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prefix := "Gateway / 서비스 미지정"
	if e.ServerID != "-" {
		s, ok := services[e.ServerID]
		if !ok {
			m.markGap(e.Time)
			return
		}
		prefix = s.Prefix
	}
	r := MonitorRecord{Event: e, Prefix: prefix}
	if v != nil {
		r.ConfigVersion = v.Digest
	}
	key := e.RunID + e.RequestID
	prior, exists := m.active[key]
	switch e.Type {
	case "request_start":
		if exists {
			return
		}
		if len(m.active) >= 4096 {
			m.markGap(e.Time)
			return
		}
		m.active[key] = r
		m.incoming(r, 1)
		m.currentActive++
	case "request_update":
		if !exists {
			m.markGap(e.Time)
			return
		}
		m.incoming(prior, -1)
		m.incoming(r, 1)
		m.active[key] = r
	case "request_end":
		if exists {
			m.incoming(prior, -1)
			m.incoming(r, 1)
			delete(m.active, key)
		} else {
			m.markGap(e.Time)
		}
		if m.currentActive > 0 {
			m.currentActive--
		}
		m.addEnd(r)
	}
	m.observed[e.Time.Unix()/60] = true
	m.trim(e.Time)
}
func (m *requestMonitor) addEnd(r MonitorRecord) {
	k := keyFor(r, r.Time)
	b := m.buckets[k]
	b.Ended++
	if r.Status >= 100 {
		b.Known++
	}
	if r.Status >= 400 && r.Status < 500 {
		b.Errors4++
	}
	if r.Status >= 500 {
		b.Errors5++
	}
	if r.Kind == "http" && r.Outcome != "interrupted" {
		b.Hist.add(r.Duration)
	}
	if r.UsageKnown {
		b.UsageRequests++
		b.InputTokens += r.InputTokens
		b.OutputTokens += r.OutputTokens
		b.TotalTokens += r.TotalTokens
	}
	m.buckets[k] = b
	m.details = append(m.details, r)
	if len(m.details) > detailLimit {
		copy(m.details, m.details[len(m.details)-detailLimit:])
		m.details = m.details[:detailLimit]
		m.detailLimited = true
	}
}
func (m *requestMonitor) trim(now time.Time) {
	if m.lastTrim == now.Unix()/60 && len(m.buckets) <= bucketLimit {
		return
	}
	m.lastTrim = now.Unix() / 60
	cut := now.Add(-monitorWindow).Unix() / 60
	for k := range m.buckets {
		if k.Minute < cut {
			delete(m.buckets, k)
		}
	}
	for k := range m.observed {
		if k < cut {
			delete(m.observed, k)
			delete(m.gaps, k)
		}
	}
	for minute := range m.gaps {
		if minute < cut {
			delete(m.gaps, minute)
		}
	}
	for len(m.buckets) > bucketLimit {
		var oldest int64 = math.MaxInt64
		for k := range m.buckets {
			if k.Minute < oldest {
				oldest = k.Minute
			}
		}
		for k := range m.buckets {
			if k.Minute == oldest {
				delete(m.buckets, k)
			}
		}
		delete(m.observed, oldest)
		m.markGap(time.Unix(oldest*60, 0))
	}
	i := 0
	for i < len(m.details) && m.details[i].Time.Before(now.Add(-monitorWindow)) {
		i++
	}
	if i > 0 {
		m.details = append([]MonitorRecord(nil), m.details[i:]...)
	}
}
func (m *requestMonitor) end(run string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if run != m.run {
		return
	}
	now := time.Now().UTC()
	for key, r := range m.active {
		r.Type = "request_end"
		r.Time = now
		r.Status = 0
		r.Outcome = "interrupted"
		r.ErrorCode = "process_interrupted"
		r.Stage = "gateway"
		r.Duration = int64(now.Sub(r.Started))
		m.addEnd(r)
		delete(m.active, key)
	}
	m.running = false
	m.currentActive = 0
}
func matches(q MonitorQuery, service, kind, outcome string) bool {
	return (q.Service == "" || q.Service == service) && (q.Kind == "" || q.Kind == kind) && (q.Outcome == "" || q.Outcome == outcome)
}

// RequestMonitoring never takes the manager operation lock or reads credentials.
func (m *Manager) RequestMonitoring(q MonitorQuery) MonitorView {
	if m.monitor == nil {
		return MonitorView{}
	}
	return m.monitor.query(q, time.Now().UTC())
}
func (m *requestMonitor) query(q MonitorQuery, now time.Time) MonitorView {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.trim(now)
	if q.Minutes != 15 {
		q.Minutes = 60
	}
	since := now.Add(-time.Duration(q.Minutes) * time.Minute).Truncate(time.Minute)
	until := now
	if q.Minute >= since.Unix()/60 && q.Minute <= now.Unix()/60 {
		since = time.Unix(q.Minute*60, 0).UTC()
		until = since.Add(time.Minute)
		if until.After(now) {
			until = now
		}
	}
	// Live observations can have the same clock reading as the query. Keep
	// historical minute windows half-open, including when now is a boundary.
	if until.Equal(now) && (q.Minute == 0 || q.Minute == now.Unix()/60) {
		until = until.Add(time.Nanosecond)
	}
	result := MonitorView{Now: now, Until: until, Since: since, Running: m.running, Supported: m.supported, Dropped: m.dropped, CurrentActive: m.currentActive, Records: []MonitorRecord{}, Services: []MonitorService{}, Clients: []MonitorClient{}, Points: []MonitorPoint{}, Errors: []MonitorError{}, DetailLimited: m.detailLimited}
	if !m.started.IsZero() {
		t := m.started
		result.CollectedSince = &t
	}
	for minute := range m.gaps {
		if minute >= since.Unix()/60 && minute <= until.Unix()/60 {
			result.Incomplete = true
		}
	}
	catalog := map[string]monitorService{}
	for id, s := range m.services {
		catalog[id] = s
	}
	for k := range m.buckets {
		if _, ok := catalog[k.Service]; !ok {
			catalog[k.Service] = monitorService{ID: k.Service, Prefix: k.Prefix}
		}
	}
	for _, s := range catalog {
		result.Catalog = append(result.Catalog, s)
	}
	sort.Slice(result.Catalog, func(i, j int) bool { return result.Catalog[i].Prefix < result.Catalog[j].Prefix })
	services := map[string]*MonitorService{}
	for id, s := range m.services {
		if q.Service == "" || q.Service == id {
			services[id] = &MonitorService{monitorService: s}
		}
	}
	points := map[int64]*MonitorPoint{}
	for t := since; t.Before(until); t = t.Add(time.Minute) {
		minute := t.Unix() / 60
		points[minute] = &MonitorPoint{Time: t, Observed: m.observed[minute] && !m.gaps[minute]}
	}
	errorCounts := map[string]uint64{}
	clients := map[string]*MonitorClient{}
	clientModels := map[string]map[string]MonitorModelUsage{}
	for k, b := range m.buckets {
		if b.Incoming == 0 && b.Ended == 0 {
			continue
		}
		if (q.Error != "" && k.Outcome != "" && q.Error != k.Error) || k.Minute < since.Unix()/60 || !time.Unix(k.Minute*60, 0).Before(until) || (q.Service != "" && q.Service != k.Service) || (q.Kind != "" && q.Kind != k.Kind) || (k.Outcome != "" && q.Outcome != "" && q.Outcome != k.Outcome) {
			continue
		}
		key := clientKey(k.Client)
		client := clients[key]
		if client == nil {
			client = &MonitorClient{IP: key, Models: []MonitorModelUsage{}}
			clients[key] = client
		}
		client.add(b)
		if b.UsageRequests > 0 {
			models := clientModels[key]
			if models == nil {
				models = map[string]MonitorModelUsage{}
				clientModels[key] = models
			}
			model := k.Model
			if model == "" {
				model = "모델 미확인"
			}
			usage := models[model]
			usage.Model = model
			usage.UsageRequests += b.UsageRequests
			usage.InputTokens += b.InputTokens
			usage.OutputTokens += b.OutputTokens
			usage.TotalTokens += b.TotalTokens
			models[model] = usage
		}
		if b.Ended+b.Incoming > 0 {
			t := time.Unix(k.Minute*60, 0).UTC()
			if client.Last == nil || client.Last.Before(t) {
				client.Last = &t
			}
		}
		if q.Client != "" && q.Client != key {
			continue
		}
		result.Metrics.add(b)
		s := services[k.Service]
		if s == nil {
			s = &MonitorService{monitorService: monitorService{ID: k.Service, Prefix: k.Prefix, Enabled: false}}
			services[k.Service] = s
		}
		s.add(b)
		if b.Ended+b.Incoming > 0 {
			t := time.Unix(k.Minute*60, 0).UTC()
			if s.Last == nil || s.Last.Before(t) {
				s.Last = &t
			}
		}
		if p := points[k.Minute]; p != nil {
			p.add(b)
		}
		if k.Error != "" {
			errorCounts[k.Error] += b.Ended
		}
	}
	// Start events have no terminal outcome: a result filter applies to completed
	// requests only. Current in-flight counts are always explicitly current.
	for _, r := range m.active {
		if (q.Service == "" || q.Service == r.ServerID) && (q.Kind == "" || q.Kind == r.Kind) {
			if client := clients[clientKey(r.ClientIP)]; client != nil {
				client.Active++
			}
			if q.Client != "" && q.Client != clientKey(r.ClientIP) {
				continue
			}
			result.Metrics.Active++
			if s := services[r.ServerID]; s != nil {
				s.Active++
			}
		}
	}
	for _, client := range clients {
		client.finish()
		for _, model := range clientModels[client.IP] {
			client.Models = append(client.Models, model)
		}
		sort.Slice(client.Models, func(i, j int) bool {
			if client.Models[i].TotalTokens != client.Models[j].TotalTokens {
				return client.Models[i].TotalTokens > client.Models[j].TotalTokens
			}
			return client.Models[i].Model < client.Models[j].Model
		})
		result.Clients = append(result.Clients, *client)
	}
	sort.Slice(result.Clients, func(i, j int) bool {
		if result.Clients[i].Ended != result.Clients[j].Ended {
			return result.Clients[i].Ended > result.Clients[j].Ended
		}
		return result.Clients[i].IP < result.Clients[j].IP
	})
	for _, s := range services {
		s.finish()
		result.Services = append(result.Services, *s)
	}
	sort.Slice(result.Services, func(i, j int) bool {
		if result.Services[i].Ended != result.Services[j].Ended {
			return result.Services[i].Ended > result.Services[j].Ended
		}
		return result.Services[i].Prefix < result.Services[j].Prefix
	})
	for _, p := range points {
		p.finish()
		result.Points = append(result.Points, *p)
	}
	sort.Slice(result.Points, func(i, j int) bool { return result.Points[i].Time.Before(result.Points[j].Time) })
	for code, count := range errorCounts {
		result.Errors = append(result.Errors, MonitorError{Code: code, Count: count})
	}
	sort.Slice(result.Errors, func(i, j int) bool { return result.Errors[i].Count > result.Errors[j].Count })
	if q.Offset < 0 {
		q.Offset = 0
	}
	for i := len(m.details) - 1; i >= 0; i-- {
		r := m.details[i]
		if (q.Error != "" && q.Error != r.ErrorCode) || (q.Client != "" && q.Client != clientKey(r.ClientIP)) || r.Time.Before(since) || !r.Time.Before(until) || !matches(q, r.ServerID, r.Kind, r.Outcome) {
			continue
		}
		if result.DetailCount >= q.Offset && len(result.Records) < 50 {
			result.Records = append(result.Records, r)
		}
		result.DetailCount++
	}
	for _, p := range result.Points {
		if p.Observed {
			result.Observed = true
		}
	}
	if result.Metrics.Ended+result.Metrics.Incoming > 0 {
		result.Observed = true
	}
	result.Metrics.finish()
	return result
}
func validObservation(e Event) bool {
	if len(e.Model) > 128 || (e.Model != "" && strings.TrimSpace(e.Model) != e.Model) || e.InputTokens > 1_000_000_000_000 || e.OutputTokens > 1_000_000_000_000 || e.TotalTokens > 1_000_000_000_000 {
		return false
	}
	if !e.UsageKnown && (e.InputTokens != 0 || e.OutputTokens != 0 || e.TotalTokens != 0) {
		return false
	}
	if e.ClientIP != "" {
		ip, err := netip.ParseAddr(e.ClientIP)
		if err != nil || ip.Zone() != "" || ip.Unmap().String() != e.ClientIP {
			return false
		}
	}
	if len(e.RequestID) != 32 || !isHex(e.RequestID) || (e.ServerID != "-" && (len(e.ServerID) != 64 || !isHex(e.ServerID))) || e.Time.IsZero() || e.Started.IsZero() || e.Duration < 0 || e.Status < 0 || e.Status > 599 || e.Time.Before(e.Started) {
		return false
	}
	switch e.Method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE", "OTHER":
	default:
		return false
	}
	switch e.Kind {
	case "http", "sse", "websocket", "pending":
	default:
		return false
	}
	switch e.Outcome {
	case "", "completed", "failed", "canceled":
	default:
		return false
	}
	switch e.Stage {
	case "", "gateway", "client", "connect", "tls", "response", "transfer", "discovery":
	default:
		return false
	}
	switch e.Source {
	case "gateway", "upstream":
	default:
		return false
	}
	switch e.ErrorCode {
	case "", "invalid_request", "access_denied", "unregistered_path", "concurrency_limit", "size_limit", "connection_refused", "connection_timeout", "connection_failure", "tls_failure", "response_timeout", "deadline", "upstream_4xx", "upstream_5xx", "client_canceled", "transfer_failure", "upstream_failure", "discovery_no_match", "discovery_unavailable", "unknown":
	default:
		return false
	}
	for _, v := range []*int64{e.Connect, e.TLS, e.TTFB} {
		if v != nil && (*v < 0 || *v > int64(time.Hour)) {
			return false
		}
	}
	return e.Type != "request_end" || e.Outcome != ""
}
