package desktop

import (
	"container/heap"
	"errors"
	"sort"
	"time"

	"decision-gateway/internal/events"
	"decision-gateway/internal/monitorstore"
)

// A stable key keeps pages bounded to 50 records even for multi-million-row logs.
type MonitorCursor struct {
	Time      time.Time `json:"time"`
	RunID     string    `json:"run_id"`
	RequestID string    `json:"request_id"`
}

func cursorFor(r MonitorRecord) MonitorCursor {
	return MonitorCursor{Time: r.Time, RunID: r.RunID, RequestID: r.RequestID}
}
func cursorBefore(a, b MonitorCursor) bool {
	if !a.Time.Equal(b.Time) {
		return a.Time.Before(b.Time)
	}
	if a.RunID != b.RunID {
		return a.RunID < b.RunID
	}
	return a.RequestID < b.RequestID
}

type monitorPage []MonitorRecord

func (p monitorPage) Len() int           { return len(p) }
func (p monitorPage) Less(i, j int) bool { return cursorBefore(cursorFor(p[i]), cursorFor(p[j])) }
func (p monitorPage) Swap(i, j int)      { p[i], p[j] = p[j], p[i] }
func (p *monitorPage) Push(v any)        { *p = append(*p, v.(MonitorRecord)) }
func (p *monitorPage) Pop() any          { a := *p; v := a[len(a)-1]; *p = a[:len(a)-1]; return v }

func (m *Manager) StoredRequestMonitoring(q MonitorQuery) (MonitorView, error) {
	m.op.Lock()
	w := m.history
	m.op.Unlock()
	if w == nil {
		return MonitorView{}, errors.New("저장된 모니터링 기록을 사용할 수 없습니다")
	}
	status := m.HistoryStatus()
	result, err := storedMonitoring(w.store, q, time.Now().UTC())
	result.Dropped = status.Dropped
	result.StorageError = status.Error
	return result, err
}
func storedMonitoring(store *monitorstore.Store, q MonitorQuery, now time.Time) (MonitorView, error) {
	if q.Minutes != 1440 && q.Minutes != 10080 {
		return MonitorView{}, errors.New("저장 기록은 24시간 또는 7일을 선택하세요")
	}
	until := q.Until
	if until.IsZero() || until.After(now) {
		until = now
	}
	since := until.Add(-time.Duration(q.Minutes) * time.Minute)
	bucket := 60
	if q.Minutes == 10080 {
		bucket = 360
	}
	if q.Minute != 0 {
		selected := time.Unix(q.Minute*60, 0).UTC()
		end := selected.Add(time.Duration(bucket) * time.Minute)
		if !selected.Before(until) || !end.After(since) {
			return MonitorView{}, errors.New("선택한 구간이 조회 기간을 벗어났습니다")
		}
		if selected.After(since) {
			since = selected
		}
		if end.Before(until) {
			until = end
		}
	}
	result := MonitorView{Stored: true, Supported: true, BucketMinutes: bucket, Now: now, Since: since, Until: until, Records: []MonitorRecord{}, Catalog: []monitorService{}, Services: []MonitorService{}, Clients: []MonitorClient{}, Points: []MonitorPoint{}, Errors: []MonitorError{}}
	points := map[int64]*MonitorPoint{}
	interval := time.Duration(bucket) * time.Minute
	for t := since.Truncate(interval); t.Before(until); t = t.Add(interval) {
		points[t.Unix()/60] = &MonitorPoint{Time: t}
	}
	catalog := map[string]monitorService{}
	services := map[string]*MonitorService{}
	clients := map[string]*MonitorClient{}
	clientModels := map[string]map[string]MonitorModelUsage{}
	errorCounts := map[string]uint64{}
	page := &monitorPage{}
	err := store.Scan(since, until, func(r monitorstore.Record) {
		id := r.Service
		if id == "" {
			id = "Gateway / 서비스 미지정"
		}
		catalog[id] = monitorService{ID: id, Prefix: id}
		point := points[r.Time.Truncate(interval).Unix()/60]
		// A saved end event proves a request, not uninterrupted collection coverage.
		if point != nil {
			point.Observed = true
		}
		result.Observed = true
		if result.CollectedSince == nil || r.Time.Before(*result.CollectedSince) {
			t := r.Time
			result.CollectedSince = &t
		}
		if !matches(q, id, r.Kind, r.Outcome) || (q.Error != "" && q.Error != r.ErrorCode) {
			return
		}
		b := monitorBucket{Ended: 1}
		if r.UsageKnown {
			b.UsageRequests = 1
			b.InputTokens = r.InputTokens
			b.OutputTokens = r.OutputTokens
			b.TotalTokens = r.TotalTokens
		}
		if r.Status >= 100 && r.Status <= 599 {
			b.Known = 1
		}
		if r.Status >= 400 && r.Status < 500 {
			b.Errors4 = 1
		}
		if r.Status >= 500 && r.Status <= 599 {
			b.Errors5 = 1
		}
		if r.Kind == "http" && r.Outcome != "interrupted" {
			b.Hist.add(r.DurationNS)
		}
		ip := clientKey(r.ClientIP)
		c := clients[ip]
		if c == nil {
			c = &MonitorClient{IP: ip, Models: []MonitorModelUsage{}}
			clients[ip] = c
		}
		c.add(b)
		if r.UsageKnown {
			models := clientModels[ip]
			if models == nil {
				models = map[string]MonitorModelUsage{}
				clientModels[ip] = models
			}
			model := r.Model
			if model == "" {
				model = "모델 미확인"
			}
			usage := models[model]
			usage.Model = model
			usage.UsageRequests++
			usage.InputTokens += r.InputTokens
			usage.OutputTokens += r.OutputTokens
			usage.TotalTokens += r.TotalTokens
			models[model] = usage
		}
		if c.Last == nil || r.Time.After(*c.Last) {
			t := r.Time
			c.Last = &t
		}
		if q.Client != "" && q.Client != ip {
			return
		}
		result.Metrics.add(b)
		service := services[id]
		if service == nil {
			service = &MonitorService{monitorService: catalog[id]}
			services[id] = service
		}
		service.add(b)
		if service.Last == nil || r.Time.After(*service.Last) {
			t := r.Time
			service.Last = &t
		}
		if point != nil {
			point.add(b)
		}
		if r.ErrorCode != "" {
			errorCounts[r.ErrorCode]++
		}
		result.DetailCount++
		record := MonitorRecord{Prefix: id, Event: Event{Version: 2, Type: "request_end", Time: r.Time, RunID: r.RunID, RequestID: r.RequestID, ServerID: id, Status: r.Status, Duration: r.DurationNS, Telemetry: events.Telemetry{ClientIP: r.ClientIP, Model: r.Model, ModelAlias: r.ModelAlias, UsageKnown: r.UsageKnown, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, TotalTokens: r.TotalTokens, Started: r.Started, Method: r.Method, Kind: r.Kind, Outcome: r.Outcome, ErrorCode: r.ErrorCode, Stage: r.Stage, Source: r.Source, Connect: r.Connect, TLS: r.TLS, TTFB: r.TTFB}}}
		key := cursorFor(record)
		if q.Before != nil && !cursorBefore(key, *q.Before) {
			return
		}
		if page.Len() < 51 {
			heap.Push(page, record)
		} else if cursorBefore(cursorFor((*page)[0]), key) {
			heap.Pop(page)
			heap.Push(page, record)
		}
	})
	if err != nil {
		return MonitorView{}, errors.New("저장 로그를 읽지 못했습니다. 파일 권한이나 손상 여부를 확인하세요")
	}
	sort.Slice(*page, func(i, j int) bool { return cursorBefore(cursorFor((*page)[j]), cursorFor((*page)[i])) })
	if page.Len() > 50 {
		next := cursorFor((*page)[49])
		result.NextCursor = &next
		*page = (*page)[:50]
	}
	result.Records = append(result.Records, (*page)...)
	for _, s := range catalog {
		result.Catalog = append(result.Catalog, s)
	}
	sort.Slice(result.Catalog, func(i, j int) bool { return result.Catalog[i].Prefix < result.Catalog[j].Prefix })
	for _, s := range services {
		s.finish()
		result.Services = append(result.Services, *s)
	}
	sort.Slice(result.Services, func(i, j int) bool {
		a, b := result.Services[i], result.Services[j]
		if a.Ended != b.Ended {
			return a.Ended > b.Ended
		}
		return a.Prefix < b.Prefix
	})
	for _, c := range clients {
		c.finish()
		for _, model := range clientModels[c.IP] {
			c.Models = append(c.Models, model)
		}
		sort.Slice(c.Models, func(i, j int) bool {
			if c.Models[i].TotalTokens != c.Models[j].TotalTokens {
				return c.Models[i].TotalTokens > c.Models[j].TotalTokens
			}
			return c.Models[i].Model < c.Models[j].Model
		})
		result.Clients = append(result.Clients, *c)
	}
	sort.Slice(result.Clients, func(i, j int) bool {
		a, b := result.Clients[i], result.Clients[j]
		if a.Ended != b.Ended {
			return a.Ended > b.Ended
		}
		return a.IP < b.IP
	})
	for _, p := range points {
		p.finish()
		result.Points = append(result.Points, *p)
	}
	sort.Slice(result.Points, func(i, j int) bool { return result.Points[i].Time.Before(result.Points[j].Time) })
	for code, n := range errorCounts {
		result.Errors = append(result.Errors, MonitorError{Code: code, Count: n})
	}
	sort.Slice(result.Errors, func(i, j int) bool {
		a, b := result.Errors[i], result.Errors[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Code < b.Code
	})
	result.Metrics.finish()
	return result, nil
}
