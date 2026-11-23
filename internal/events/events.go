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

type Event struct {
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
	ack           chan struct{}
}

type Reporter struct {
	mu                               sync.Mutex
	queue                            chan Event
	failed                           chan struct{}
	runID                            string
	total, errors4, errors5, dropped uint64
	duration                         int64
}

func New(w io.Writer) *Reporter {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil
	}
	r := &Reporter{queue: make(chan Event, 256), failed: make(chan struct{}), runID: hex.EncodeToString(id[:])}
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
	e.Version, e.RunID, e.Time = 1, r.runID, time.Now().UTC()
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

func (r *Reporter) Request(id, server string, status int, duration time.Duration) {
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
	r.emit(Event{Type: "request", Request: id, Server: server, Status: status, Duration: int64(duration)})
	r.snapshot()
}

// Snapshot reports absolute totals so later snapshots recover from a full queue.
func (r *Reporter) Snapshot() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snapshot()
}

func (r *Reporter) snapshot() {
	r.emit(Event{Type: "snapshot", Total: r.total, Errors4: r.errors4, Errors5: r.errors5, DurationTotal: r.duration, Dropped: r.dropped})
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
