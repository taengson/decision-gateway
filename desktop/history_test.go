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

func TestUsageHistoryFiltersAndBoundaries(t *testing.T) {
	manager := &Manager{}
	if err := manager.EnableHistory(filepath.Join(t.TempDir(), "logs")); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 23, 0, 0, 0, time.UTC)
	for i, ip := range []string{"192.168.1.1", "192.168.2.1"} {
		manager.history.enqueue(Event{Time: at.Add(time.Duration(i) * time.Hour), Telemetry: events.Telemetry{ClientIP: ip}}, "/web")
	}
	manager.history.close()
	got, err := manager.UsageHistory(HistoryQuery{Start: at, Hours: 2, Network: "192.168.1.99/24"})
	if err != nil || len(got.Hours) != 2 || got.Hours[0].Services["/web"] != 1 || len(got.Hours[1].Services) != 0 {
		t.Fatalf("usage: %+v %v", got, err)
	}
	all, err := manager.UsageHistory(HistoryQuery{Start: at, Hours: 2})
	if err != nil || all.Hours[1].Services["/web"] != 1 {
		t.Fatalf("all: %+v %v", all, err)
	}
	for _, q := range []HistoryQuery{{Start: at, Hours: 1, Network: "invalid"}, {Start: at, Hours: 745}, {Hours: 1}} {
		if _, err := manager.UsageHistory(q); err == nil {
			t.Fatalf("invalid query accepted: %+v", q)
		}
	}
}
