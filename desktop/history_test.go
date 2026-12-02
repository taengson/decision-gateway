package desktop

import (
	"decision-gateway/internal/events"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryPersistsAcrossReopen(t *testing.T) {
	root := filepath.Join(t.TempDir(), "logs")
	manager := &Manager{}
	if err := manager.EnableHistory(root); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	manager.history.enqueue(Event{Time: at, RunID: "run", RequestID: "request", Status: 503, Duration: 5e6, Telemetry: events.Telemetry{Started: at.Add(-time.Second), Kind: "http", Method: "GET", Outcome: "failed"}}, "/service")
	manager.history.close()
	manager.history = nil
	restarted := &Manager{}
	if err := restarted.EnableHistory(root); err != nil {
		t.Fatal(err)
	}
	defer restarted.history.close()
	got, err := restarted.MonitoringHistory(HistoryQuery{Start: at, Hours: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.Hours[0].Ended != 1 || got.Hours[0].Errors5 != 1 {
		t.Fatalf("unexpected summary %+v", got.Hours)
	}
	page, err := restarted.HistoryHour(at, 0)
	if err != nil || len(page.Records) != 1 || page.Records[0].Service != "/service" {
		t.Fatalf("unexpected page %+v %v", page, err)
	}
}
