package events

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestEventsAndSnapshot(t *testing.T) {
	var output bytes.Buffer
	r := New(&output)
	if r == nil {
		t.Fatal("failed to initialize reporter")
	}
	r.Lifecycle("ready", "")
	r.Request("request-id", "server-id", 502, 5*time.Millisecond)
	r.Flush()
	dec := json.NewDecoder(&output)
	var ready, request, snapshot Event
	for _, e := range []*Event{&ready, &request, &snapshot} {
		if err := dec.Decode(e); err != nil {
			t.Fatal(err)
		}
	}
	if ready.Type != "ready" || ready.Version != 1 || ready.RunID == "" || request.Status != 502 || snapshot.Total != 1 || snapshot.Errors5 != 1 || snapshot.DurationTotal != int64(5*time.Millisecond) {
		t.Fatalf("unexpected events: %+v %+v %+v", ready, request, snapshot)
	}
	if ready.RunID != request.RunID || strings.Contains(output.String(), "secret") {
		t.Fatal("unexpected event content")
	}
}

func TestSlowConsumerDoesNotBlockRequests(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	r := New(writer)
	done := make(chan struct{})
	go func() {
		for i := 0; i < 10000; i++ {
			r.Request("request", "service", 200, time.Millisecond)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("requests blocked by event consumer")
	}
	r.mu.Lock()
	dropped := r.dropped
	r.mu.Unlock()
	if dropped == 0 {
		t.Fatal("expected bounded queue to drop events")
	}
}

func TestV2SequenceAndActiveSnapshot(t *testing.T) {
	var out bytes.Buffer
	r := NewVersion(&out, 2)
	r.Lifecycle("ready", "")
	started := time.Now().UTC()
	v := Telemetry{Started: started, Method: "GET", Kind: "http", Source: "gateway"}
	r.Start("request", v)
	r.Snapshot()
	r.End("request", "-", 200, time.Millisecond, v)
	r.Flush()
	d := json.NewDecoder(&out)
	var previous uint64
	var activeSeen bool
	for d.More() {
		var e Event
		if err := d.Decode(&e); err != nil {
			t.Fatal(err)
		}
		if e.Version != 2 || e.Sequence != previous+1 {
			t.Fatal("sequence gap")
		}
		previous = e.Sequence
		if e.Type == "snapshot" && e.Active == 1 {
			activeSeen = true
		}
	}
	if !activeSeen || previous != 5 {
		t.Fatal("missing lifecycle observations")
	}
	old, _ := json.Marshal(Event{Version: 1, Telemetry: v})
	if strings.Contains(string(old), "started_at") || strings.Contains(string(old), "method") {
		t.Fatal("v2 fields leaked into v1")
	}
	if NewVersion(io.Discard, 3) != nil {
		t.Fatal("unknown version accepted")
	}
}
