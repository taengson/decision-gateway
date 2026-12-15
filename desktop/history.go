package desktop

import (
	"decision-gateway/internal/monitorstore"
	"errors"
	"net/netip"
	"sync"
	"time"
)

type historyWriter struct {
	store           *monitorstore.Store
	queue           chan monitorstore.Record
	done            chan struct{}
	mu              sync.Mutex
	dropped         uint64
	lastError, path string
}
type HistoryStatus struct {
	Enabled bool   `json:"enabled"`
	Dropped uint64 `json:"dropped"`
	Error   string `json:"error,omitempty"`
	Path    string `json:"path,omitempty"`
}
type HistoryQuery struct {
	Start   time.Time `json:"start"`
	Hours   int       `json:"hours"`
	Network string    `json:"network,omitempty"`
}
type HistoryResult struct {
	Hours  []monitorstore.Summary `json:"hours"`
	Status HistoryStatus          `json:"status"`
}
type HistoryPage struct {
	Records []monitorstore.Record `json:"records"`
	More    bool                  `json:"more"`
}

func (m *Manager) EnableHistory(path string) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed || m.history != nil {
		return errors.New("history unavailable")
	}
	store, err := monitorstore.Open(path)
	if err != nil {
		m.historyError = err.Error()
		return err
	}
	w := &historyWriter{store: store, path: path, queue: make(chan monitorstore.Record, 4096), done: make(chan struct{})}
	m.mu.Lock()
	m.history = w
	m.mu.Unlock()
	go func() {
		defer close(w.done)
		for r := range w.queue {
			if err := w.store.Append(r); err != nil {
				w.mu.Lock()
				w.dropped++
				w.lastError = err.Error()
				w.mu.Unlock()
			}
		}
	}()
	return nil
}
func (w *historyWriter) enqueue(e Event, prefix string) {
	r := monitorstore.Record{Source: e.Source, Connect: e.Connect, TLS: e.TLS, TTFB: e.TTFB, Time: e.Time, Started: e.Started, RequestID: e.RequestID, RunID: e.RunID, Service: prefix, ClientIP: e.ClientIP, Model: e.Model, ModelAlias: e.ModelAlias, UsageKnown: e.UsageKnown, InputTokens: e.InputTokens, OutputTokens: e.OutputTokens, TotalTokens: e.TotalTokens, Method: e.Method, Kind: e.Kind, Status: e.Status, Outcome: e.Outcome, ErrorCode: e.ErrorCode, Stage: e.Stage, DurationNS: e.Duration}
	select {
	case w.queue <- r:
	default:
		w.mu.Lock()
		w.dropped++
		w.lastError = "저장 대기열이 가득 찼습니다"
		w.mu.Unlock()
	}
}
func (w *historyWriter) close() { close(w.queue); <-w.done }
func (m *Manager) HistoryStatus() HistoryStatus {
	m.op.Lock()
	defer m.op.Unlock()
	if m.history == nil {
		return HistoryStatus{Error: m.historyError}
	}
	w := m.history
	w.mu.Lock()
	defer w.mu.Unlock()
	return HistoryStatus{Enabled: true, Dropped: w.dropped, Error: w.lastError, Path: w.path}
}
func (m *Manager) MonitoringHistory(q HistoryQuery) (HistoryResult, error) {
	if q.Start.IsZero() || q.Hours < 1 || q.Hours > 744 {
		return HistoryResult{}, errors.New("invalid history range")
	}
	m.op.Lock()
	w := m.history
	m.op.Unlock()
	if w == nil {
		return HistoryResult{}, errors.New("기록 저장을 사용할 수 없습니다")
	}
	result := HistoryResult{Hours: make([]monitorstore.Summary, 0, q.Hours), Status: m.HistoryStatus()}
	start := q.Start.UTC().Truncate(time.Hour)
	for i := 0; i < q.Hours; i++ {
		hour, err := w.store.SummarizeHour(start.Add(time.Duration(i) * time.Hour))
		if err != nil {
			return HistoryResult{}, err
		}
		result.Hours = append(result.Hours, hour)
	}
	return result, nil
}
func (m *Manager) HistoryHour(t time.Time, offset int) (HistoryPage, error) {
	m.op.Lock()
	w := m.history
	m.op.Unlock()
	if w == nil {
		return HistoryPage{}, errors.New("기록 저장을 사용할 수 없습니다")
	}
	records, more, err := w.store.ReadHour(t, offset, 50)
	return HistoryPage{Records: records, More: more}, err
}

// UsageHistory returns only service counts; individual client addresses stay local.
func (m *Manager) UsageHistory(q HistoryQuery) (UsageResult, error) {
	if q.Start.IsZero() || q.Hours < 1 || q.Hours > 744 {
		return UsageResult{}, errors.New("invalid history range")
	}
	var network *netip.Prefix
	if q.Network != "" {
		prefix, err := netip.ParsePrefix(q.Network)
		if err != nil {
			return UsageResult{}, errors.New("올바른 네트워크 대역을 입력하세요. 예: 192.168.10.0/24")
		}
		prefix = prefix.Masked()
		network = &prefix
	}
	m.op.Lock()
	w := m.history
	m.op.Unlock()
	if w == nil {
		return UsageResult{}, errors.New("기록 저장을 사용할 수 없습니다")
	}
	result := UsageResult{Hours: make([]monitorstore.UsageHour, 0, q.Hours), Status: m.HistoryStatus()}
	start := q.Start.UTC().Truncate(time.Hour)
	for i := 0; i < q.Hours; i++ {
		hour, err := w.store.Usage(start.Add(time.Duration(i)*time.Hour), network)
		if err != nil {
			return UsageResult{}, err
		}
		result.Hours = append(result.Hours, hour)
	}
	return result, nil
}

type UsageResult struct {
	Hours  []monitorstore.UsageHour `json:"hours"`
	Status HistoryStatus            `json:"status"`
}
