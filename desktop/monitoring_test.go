package desktop

import (
	gatewayconfig "decision-gateway/internal/config"
	"decision-gateway/internal/events"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func observation(id, kind string, now time.Time) Event {
	return Event{Version: 2, Type: kind, RunID: strings.Repeat("a", 32), RequestID: id, ServerID: "-", Time: now, Telemetry: events.Telemetry{Started: now, Method: "GET", Kind: "http", Source: "gateway"}}
}

func TestMonitorMinuteBoundaryAndLiveClock(t *testing.T) {
	m := newRequestMonitor()
	now := time.Date(2026, 12, 14, 12, 1, 0, 0, time.UTC)
	m.begin(strings.Repeat("a", 32), nil, nil, 2, now.Add(-time.Minute))
	e := observation(strings.Repeat("b", 32), "request_start", now)
	m.observe(e, nil, nil)
	e.Type, e.Status, e.Outcome = "request_end", 200, "completed"
	m.observe(e, nil, nil)
	live := m.query(MonitorQuery{}, now)
	if live.DetailCount != 1 || live.Metrics.Ended != 1 {
		t.Fatalf("live boundary: %+v", live)
	}
	historic := m.query(MonitorQuery{Minute: now.Add(-time.Minute).Unix() / 60}, now)
	if historic.DetailCount != 0 || historic.Metrics.Ended != 0 {
		t.Fatalf("historical boundary: %+v", historic)
	}
}
func TestMonitorAggregationFiltersAndStreams(t *testing.T) {
	m := newRequestMonitor()
	now := time.Now().UTC()
	services := map[string]monitorService{"service": {ID: "service", Prefix: "/api", Enabled: true}}
	m.begin(strings.Repeat("a", 32), nil, services, 2, now)
	for i, kind := range []string{"http", "http", "sse", "websocket"} {
		id := strings.Repeat(string(rune('a'+i)), 32)
		e := observation(id, "request_start", now.Add(-time.Minute))
		m.observe(e, nil, services)
		e.ServerID = "service"
		e.Type = "request_update"
		e.Kind = kind
		m.observe(e, nil, services)
		e.Type = "request_end"
		e.Time = now
		e.Status = 200
		e.Source = "upstream"
		e.Outcome = "completed"
		e.Duration = int64(time.Millisecond)
		if kind != "http" {
			e.Duration = int64(10 * time.Minute)
		}
		if i == 1 {
			e.Status = 504
			e.Outcome = "failed"
			e.ErrorCode = "upstream_5xx"
		}
		m.observe(e, nil, services)
	}
	v := m.query(MonitorQuery{}, now.Add(time.Second))
	if v.Metrics.Incoming != 4 || v.Metrics.Ended != 4 || v.Metrics.Errors5 != 1 || v.Metrics.Active != 0 || v.Metrics.P95 == nil || *v.Metrics.P95 > 1.2 {
		t.Fatalf("bad aggregate: %+v", v.Metrics)
	}
	f := m.query(MonitorQuery{Kind: "http", Outcome: "failed", Error: "upstream_5xx"}, now.Add(time.Second))
	if f.Metrics.Ended != 1 || f.Metrics.Incoming != 2 || f.DetailCount != 1 {
		t.Fatalf("filters mismatch: %+v", f)
	}
	if v.Records[0].Prefix != "/api" {
		t.Fatal("missing immutable label")
	}
	for _, b := range v.Points {
		if b.Time.Equal(now.Add(-time.Minute).Truncate(time.Minute)) && b.Incoming != 4 {
			t.Fatal("incoming not bucketed by start")
		}
	}
}

func TestMonitorClientAggregationAndFiltering(t *testing.T) {
	m := newRequestMonitor()
	now := time.Now().UTC()
	m.begin(strings.Repeat("a", 32), nil, nil, 2, now)
	for i, ip := range []string{"192.168.1.10", "192.168.1.11", "192.168.1.10", ""} {
		e := observation(strings.Repeat(string(rune('a'+i)), 32), "request_start", now)
		e.ClientIP = ip
		m.observe(e, nil, nil)
		if i == 2 {
			continue
		}
		e.Type = "request_end"
		e.Time = now.Add(time.Millisecond)
		e.Status = 200
		e.Outcome = "completed"
		if i == 1 {
			e.Status = 503
			e.Outcome = "failed"
			e.ErrorCode = "upstream_5xx"
		}
		m.observe(e, nil, nil)
	}
	v := m.query(MonitorQuery{Client: "192.168.1.10"}, now.Add(time.Second))
	if v.Metrics.Incoming != 2 || v.Metrics.Ended != 1 || v.Metrics.Active != 1 || v.DetailCount != 1 || v.Records[0].ClientIP != "192.168.1.10" || len(v.Clients) != 3 {
		t.Fatalf("client filter: %+v", v)
	}
	v = m.query(MonitorQuery{Client: "192.168.1.11", Outcome: "failed"}, now.Add(time.Second))
	if v.Metrics.Ended != 1 || v.Metrics.Errors5 != 1 || v.DetailCount != 1 {
		t.Fatalf("client error filter: %+v", v)
	}
	v = m.query(MonitorQuery{Client: "unknown"}, now.Add(time.Second))
	if v.DetailCount != 1 || v.Records[0].ClientIP != "" {
		t.Fatal("unknown client lost")
	}
	e := observation(strings.Repeat("f", 32), "request_end", now)
	e.Outcome = "completed"
	e.ClientIP = "192.168.1.1 injected"
	if validObservation(e) {
		t.Fatal("invalid client IP accepted")
	}
}
func TestMonitorInterruptionRetentionAndHistogram(t *testing.T) {
	m := newRequestMonitor()
	now := time.Now().UTC()
	e := observation(strings.Repeat("b", 32), "request_start", now)
	m.begin(e.RunID, nil, nil, 2, now)
	m.observe(e, nil, nil)
	m.end(e.RunID)
	v := m.query(MonitorQuery{}, now.Add(time.Second))
	if v.Metrics.Active != 0 || v.Records[0].Outcome != "interrupted" || v.Records[0].Status != 0 {
		t.Fatal("stale active request after stop")
	}
	m.trim(now.Add(2 * time.Hour))
	if len(m.details) != 0 || len(m.buckets) != 0 {
		t.Fatal("retention failed")
	}
	var a, b monitorHistogram
	a.add(int64(time.Millisecond))
	for i := 0; i < 99; i++ {
		b.add(int64(time.Second))
	}
	a.merge(b)
	p := a.percentile(.95)
	if p == nil || *p < 1000 || *p > 1200 {
		t.Fatalf("merged p95: %v", p)
	}
	var overflow monitorHistogram
	overflow[len(overflow)-1] = 1
	if overflow.percentile(.95) != nil {
		t.Fatal("overflow reported as exact latency")
	}
}
func TestMonitorBoundsAndUnknownEvents(t *testing.T) {
	m := newRequestMonitor()
	now := time.Now().UTC()
	e := observation(strings.Repeat("c", 32), "request_end", now)
	e.Status = 200
	e.Outcome = "completed"
	for i := 0; i < detailLimit+10; i++ {
		m.observe(e, nil, nil)
	}
	if len(m.details) != detailLimit || !m.detailLimited || !m.incomplete {
		t.Fatal("unbounded details or missing incomplete marker")
	}
	e.Method = "SECRET"
	if validObservation(e) {
		t.Fatal("arbitrary method accepted")
	}
	e.Method = "GET"
	e.ErrorCode = "SECRET"
	if validObservation(e) {
		t.Fatal("arbitrary error accepted")
	}
	data, _ := json.Marshal(m.query(MonitorQuery{}, now.Add(time.Second)))
	if strings.Contains(string(data), "SECRET") {
		t.Fatal("unsafe producer fields leaked")
	}
}
func TestMonitorSnapshotRepairsActiveWithoutInventingResult(t *testing.T) {
	m := newRequestMonitor()
	now := time.Now().UTC()
	e := observation(strings.Repeat("d", 32), "request_start", now)
	m.begin(e.RunID, nil, nil, 2, now)
	m.observe(e, nil, nil)
	m.snapshot(Event{Time: now.Add(time.Second), Dropped: 2, Telemetry: events.Telemetry{Active: 0}})
	v := m.query(MonitorQuery{}, now.Add(2*time.Second))
	if v.Metrics.Active != 0 || !v.Incomplete || v.Records[0].ErrorCode != "observation_gap" || v.Records[0].Status != 0 {
		t.Fatalf("snapshot repair: %+v", v)
	}
}

func TestManagerV2MonitoringEndToEnd(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		w.WriteHeader(504)
	}))
	defer upstream.Close()
	m, err := OpenAt(binary(t), filepath.Join(t.TempDir(), "manager"))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(true)
	addr := freePort(t)
	c := Config{Listen: addr, Mappings: []Mapping{{Prefix: "/api", Type: "api", TargetURL: upstream.URL}}}
	if err = m.Save(c); err != nil {
		t.Fatal(err)
	}
	if err = m.Start(); err != nil {
		t.Fatal(err)
	}
	wait := func(check func(MonitorView) bool) MonitorView {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			v := m.RequestMonitoring(MonitorQuery{})
			if check(v) {
				return v
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("observation did not arrive")
		return MonitorView{}
	}
	response, err := http.Get("http://" + addr + "/api/PRIVATE_PATH_MARKER?PRIVATE_QUERY_MARKER=1")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	v := wait(func(v MonitorView) bool { return v.Metrics.Ended == 1 })
	if !v.Supported || !v.Running || v.Incomplete || v.Records[0].ClientIP != "127.0.0.1" || v.Records[0].Prefix != "/api" || v.Records[0].ErrorCode != "upstream_5xx" || len(v.Records[0].ConfigVersion) != 64 {
		t.Fatalf("real CLI ingestion failed: %+v", v)
	}
	stream, err := http.Get("http://" + addr + "/api/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	v = wait(func(v MonitorView) bool { return m.RequestMonitoring(MonitorQuery{Kind: "sse"}).Metrics.Active == 1 })
	sse := m.RequestMonitoring(MonitorQuery{Kind: "sse"})
	if sse.Metrics.Active != 1 || sse.Metrics.Ended != 0 || sse.Metrics.P95 != nil {
		t.Fatalf("live SSE measurement: %+v", sse)
	}
	wire, _ := json.Marshal(v)
	if strings.Contains(string(wire), "PRIVATE_") || strings.Contains(string(wire), upstream.URL) {
		t.Fatal("private request data leaked")
	}
	stream.Body.Close()
	wait(func(v MonitorView) bool { return v.Metrics.Active == 0 && v.Metrics.Ended == 2 })
	if err = m.Stop(true); err != nil {
		t.Fatal(err)
	}
	v = m.RequestMonitoring(MonitorQuery{})
	if v.Running || v.Metrics.Active != 0 || v.Metrics.Ended != 2 {
		t.Fatal("stop lost history or left active requests")
	}
}

func TestManagerPoolAssignmentsAndDeferredReset(t *testing.T) {
	releaseUpstream := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-releaseUpstream:
		}
	}))
	defer upstream.Close()
	defer close(releaseUpstream)
	manager, err := OpenAt(binary(t), filepath.Join(t.TempDir(), "pool-manager"))
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Shutdown(true)
	addr := freePort(t)
	config := Config{Listen: addr, Mappings: []Mapping{{Prefix: "/llm", Type: "api", TargetURL: upstream.URL, ModelAliases: []gatewayconfig.ModelAlias{{Alias: "fast", Model: "model-fast"}}}}, ModelPools: []gatewayconfig.ModelPool{{Prefix: "/models", Candidates: []gatewayconfig.PoolCandidate{{Service: "/llm", Alias: "fast"}}}}}
	if err = manager.Save(config); err != nil {
		t.Fatal(err)
	}
	if err = manager.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err = manager.PoolAssignments(""); err != nil {
		t.Fatalf("initial pool assignment query failed: %v", err)
	}
	response, err := http.Post("http://"+addr+"/models/v1/chat/completions", "application/json", strings.NewReader(`{"model":"auto","messages":[],"stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	waitAssignments := func(check func([]PoolAssignment) bool) []PoolAssignment {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			assignments, queryErr := manager.PoolAssignments("")
			if queryErr == nil && check(assignments) {
				return assignments
			}
			time.Sleep(20 * time.Millisecond)
		}
		assignments, queryErr := manager.PoolAssignments("")
		t.Fatalf("pool assignment state not reached: %+v, %v", assignments, queryErr)
		return nil
	}
	assigned := waitAssignments(func(a []PoolAssignment) bool {
		return len(a) == 1 && a[0].ClientIP == "127.0.0.1" && a[0].Alias == "fast" && a[0].Active == 1
	})
	if err = manager.ResetPoolAssignments("/models"); err != nil {
		t.Fatal(err)
	}
	assigned = waitAssignments(func(a []PoolAssignment) bool { return len(a) == 1 && a[0].ResetPending })
	if !assigned[0].ResetPending {
		t.Fatal("reset was not deferred while a request was active")
	}
	_ = response.Body.Close()
	waitAssignments(func(a []PoolAssignment) bool { return len(a) == 0 })
	if err = manager.Stop(true); err != nil {
		t.Fatal(err)
	}
}
func TestMonitorNoObservationIsNotZeroTraffic(t *testing.T) {
	m := newRequestMonitor()
	now := time.Now().UTC()
	v := m.query(MonitorQuery{}, now)
	if v.Observed || v.CollectedSince != nil {
		t.Fatal("unobserved window presented as collected")
	}
	m.begin("run", nil, nil, 2, now)
	v = m.query(MonitorQuery{}, now.Add(time.Second))
	if !v.Observed || v.Metrics.Ended != 0 {
		t.Fatal("observed zero not distinguishable")
	}
	m.gap(now)
	v = m.query(MonitorQuery{}, now.Add(time.Second))
	if !v.Incomplete || v.Points[len(v.Points)-1].Observed {
		t.Fatal("event gap shown as continuous coverage")
	}
}

func TestV2SequenceSanitizationAndDeduplication(t *testing.T) {
	m := &Manager{state: Starting, monitor: newRequestMonitor(), generation: 1}
	p := &child{ready: make(chan struct{}), generation: 1, version: &version{Digest: strings.Repeat("d", 64)}}
	m.process = p
	now := time.Now().UTC()
	id := strings.Repeat("e", 32)
	e := Event{Version: 2, RunID: id, Type: "ready", Time: now, Telemetry: events.Telemetry{Sequence: 1}}
	m.event(p, e)
	r := observation(id, "request_start", now)
	r.RunID = id
	r.Sequence = 2
	m.event(p, r)
	r.Type = "request_end"
	r.Sequence = 3
	r.Status = 200
	r.Outcome = "completed"
	r.Code = "PRIVATE_CODE_MARKER"
	m.event(p, r)
	m.event(p, r)
	if v := m.RequestMonitoring(MonitorQuery{}); v.Metrics.Ended != 1 || len(v.Records) != 1 || v.Records[0].Code != "" {
		t.Fatalf("duplicate or unsanitized event: %+v", v)
	}
	r.Sequence = 5
	r.Type = "snapshot"
	r.Total = 1
	m.event(p, r)
	if !m.RequestMonitoring(MonitorQuery{}).Incomplete {
		t.Fatal("sequence gap not detected")
	}
}
