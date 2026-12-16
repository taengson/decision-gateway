// Package events emits optional, bounded, nonblocking management observations.
package events

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"sync"
	"time"
)

// Telemetry contains normalized v2 observations, including the directly
// connected peer IP; request content and credentials are never included.
type Telemetry struct {
	ClientIP     string    `json:"client_ip,omitempty"`
	Model        string    `json:"model,omitempty"`
	ModelAlias   string    `json:"model_alias,omitempty"`
	UsageKnown   bool      `json:"usage_known,omitempty"`
	InputTokens  uint64    `json:"input_tokens,omitempty"`
	OutputTokens uint64    `json:"output_tokens,omitempty"`
	TotalTokens  uint64    `json:"total_tokens,omitempty"`
	Sequence     uint64    `json:"event_seq,omitempty"`
	Method       string    `json:"method,omitempty"`
	Kind         string    `json:"kind,omitempty"`
	ErrorCode    string    `json:"error_code,omitempty"`
	Outcome      string    `json:"outcome,omitempty"`
	Stage        string    `json:"error_stage,omitempty"`
	Source       string    `json:"status_source,omitempty"`
	Started      time.Time `json:"started_at,omitempty"`
	Connect      *int64    `json:"connect_ns,omitempty"`
	TLS          *int64    `json:"tls_ns,omitempty"`
	TTFB         *int64    `json:"upstream_ttfb_ns,omitempty"`
	Active       int64     `json:"active,omitempty"`
}

type Event struct {
	Telemetry
	Version        int              `json:"version"`
	RunID          string           `json:"run_id"`
	Type           string           `json:"type"`
	Time           time.Time        `json:"time"`
	Request        string           `json:"request_id,omitempty"`
	Server         string           `json:"server_id,omitempty"`
	Status         int              `json:"status,omitempty"`
	Duration       int64            `json:"duration_ns,omitempty"`
	Code           string           `json:"code,omitempty"`
	Total          uint64           `json:"total,omitempty"`
	Errors4        uint64           `json:"errors_4xx,omitempty"`
	Errors5        uint64           `json:"errors_5xx,omitempty"`
	DurationTotal  int64            `json:"duration_total_ns,omitempty"`
	Dropped        uint64           `json:"dropped,omitempty"`
	ControlID      string           `json:"control_id,omitempty"`
	PoolPrefix     string           `json:"pool_prefix,omitempty"`
	Assignments    []PoolAssignment `json:"assignments,omitempty"`
	CandidateLoads []CandidateLoad  `json:"candidate_loads,omitempty"`
	ControlError   string           `json:"control_error,omitempty"`
	ack            chan struct{}
}

type CandidateLoad struct {
	Service   string  `json:"service"`
	Alias     string  `json:"alias"`
	Available bool    `json:"available"`
	Status    string  `json:"status"`
	Running   float64 `json:"running"`
	Waiting   float64 `json:"waiting"`
}

type PoolAssignment struct {
	Pool         string     `json:"pool"`
	ClientIP     string     `json:"client_ip"`
	Service      string     `json:"service"`
	Alias        string     `json:"alias"`
	Active       int        `json:"active_requests"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	ResetPending bool       `json:"reset_pending,omitempty"`
	Fallback     bool       `json:"fallback,omitempty"`
}

// Keep the original wire contract byte-for-field compatible, including Go
// versions where omitempty does not omit a zero time.Time in embedded structs.
func (e Event) MarshalJSON() ([]byte, error) {
	if e.Version != 1 {
		type wire Event
		return json.Marshal(wire(e))
	}
	return json.Marshal(struct {
		Version       int       `json:"version"`
		RunID         string    `json:"run_id"`
		Type          string    `json:"type"`
		Time          time.Time `json:"time"`
		Request       string    `json:"request_id,omitempty"`
		Server        string    `json:"server_id,omitempty"`
		Status        int       `json:"status,omitempty"`
		Duration      int64     `json:"duration_ns,omitempty"`
		Code          string    `json:"code,omitempty"`
		Total         uint64    `json:"total,omitempty"`
		Errors4       uint64    `json:"errors_4xx,omitempty"`
		Errors5       uint64    `json:"errors_5xx,omitempty"`
		DurationTotal int64     `json:"duration_total_ns,omitempty"`
		Dropped       uint64    `json:"dropped,omitempty"`
	}{e.Version, e.RunID, e.Type, e.Time, e.Request, e.Server, e.Status, e.Duration, e.Code, e.Total, e.Errors4, e.Errors5, e.DurationTotal, e.Dropped})
}

type Reporter struct {
	mu                               sync.Mutex
	queue                            chan Event
	failed                           chan struct{}
	runID                            string
	total, errors4, errors5, dropped uint64
	duration                         int64
	version                          int
	sequence                         uint64
	active                           int64
}

func New(w io.Writer) *Reporter { return NewVersion(w, 1) }

func NewVersion(w io.Writer, version int) *Reporter {
	if version != 1 && version != 2 {
		return nil
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil
	}
	r := &Reporter{queue: make(chan Event, 256), failed: make(chan struct{}), runID: hex.EncodeToString(id[:]), version: version}
	go func() {
		enc := json.NewEncoder(w)
		for event := range r.queue {
			if event.ack != nil {
				close(event.ack)
				continue
			}
			if enc.Encode(event) != nil {
				close(r.failed)
				return
			}
		}
	}()
	return r
}

// Failed closes if the management stream can no longer be written.
func (r *Reporter) Failed() <-chan struct{} { return r.failed }

func (r *Reporter) emit(e Event) {
	e.Version, e.RunID, e.Time = r.version, r.runID, time.Now().UTC()
	if r.version == 2 {
		r.sequence++
		e.Sequence = r.sequence
	}
	select {
	case r.queue <- e:
	default:
		r.dropped++
	}
}

func (r *Reporter) Lifecycle(kind, code string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.emit(Event{Type: kind, Code: code})
}

// ControlReply writes private parent-management results through the same
// ordered output queue as events. It waits for queue capacity so a result is
// never silently dropped and may always be refreshed by the next query.
func (r *Reporter) ControlReply(id, kind, prefix string, assignments []PoolAssignment, controlError string) bool {
	return r.ControlReplyWithLoads(id, kind, prefix, assignments, nil, controlError)
}

func (r *Reporter) ControlReplyWithLoads(id, kind, prefix string, assignments []PoolAssignment, loads []CandidateLoad, controlError string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := Event{Version: r.version, RunID: r.runID, Type: kind, Time: time.Now().UTC(), ControlID: id, PoolPrefix: prefix, Assignments: assignments, CandidateLoads: loads, ControlError: controlError}
	if r.version == 2 {
		r.sequence++
		e.Sequence = r.sequence
	}
	select {
	case r.queue <- e:
		return true
	case <-r.failed:
		return false
	}
}

func (r *Reporter) Request(id, server string, status int, duration time.Duration) {
	r.End(id, server, status, duration, Telemetry{})
}

func (r *Reporter) Start(id string, t Telemetry) {
	if r.version != 2 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active++
	r.emit(Event{Type: "request_start", Request: id, Server: "-", Telemetry: t})
}
func (r *Reporter) Update(id, server string, t Telemetry) {
	if r.version != 2 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.emit(Event{Type: "request_update", Request: id, Server: server, Telemetry: t})
}
func (r *Reporter) End(id, server string, status int, duration time.Duration, t Telemetry) {
	// v1 reported gateway cancellation as a generated 502.
	if r.version == 1 && status == 0 {
		status = 502
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.total++
	r.duration += int64(duration)
	if status >= 400 && status < 500 {
		r.errors4++
	}
	if status >= 500 && status < 600 {
		r.errors5++
	}
	kind := "request"
	if r.version == 2 {
		kind = "request_end"
		if r.active > 0 {
			r.active--
		}
	} else {
		t = Telemetry{}
	}
	r.emit(Event{Type: kind, Request: id, Server: server, Status: status, Duration: int64(duration), Telemetry: t})
	r.snapshot()
}

// Snapshot reports absolute totals so later snapshots recover from a full queue.
func (r *Reporter) Snapshot() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snapshot()
}

func (r *Reporter) snapshot() {
	t := Telemetry{}
	if r.version == 2 {
		t.Active = r.active
	}
	r.emit(Event{Type: "snapshot", Total: r.total, Errors4: r.errors4, Errors5: r.errors5, DurationTotal: r.duration, Dropped: r.dropped, Telemetry: t})
}

// Flush gives a consuming parent a bounded opportunity to read queued events.
func (r *Reporter) Flush() {
	ack := make(chan struct{})
	select {
	case r.queue <- Event{ack: ack}:
	default:
		return
	}
	select {
	case <-ack:
	case <-time.After(200 * time.Millisecond):
	}
}
