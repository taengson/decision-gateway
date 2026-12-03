package desktop

import (
	"decision-gateway/internal/monitorstore"
	"fmt"
	"testing"
	"time"
)

func TestStoredMonitoringRangeFiltersAndLatency(t *testing.T) {
	store, _ := monitorstore.Open(t.TempDir())
	until := time.Date(2026, 12, 3, 1, 30, 0, 0, time.UTC)
	records := []monitorstore.Record{
		{Time: until.Add(-25 * time.Hour), Service: "/old", ClientIP: "10.0.0.1", Kind: "http", Status: 200, Outcome: "completed", DurationNS: 1e6},
		{Time: until.Add(-23 * time.Hour), Service: "/web", ClientIP: "10.0.0.1", Kind: "http", Status: 200, Outcome: "completed", DurationNS: 1e6},
		{Time: until.Add(-22 * time.Hour), Service: "/web", ClientIP: "10.0.0.2", Kind: "http", Status: 503, Outcome: "failed", ErrorCode: "upstream_5xx", DurationNS: 2e6},
		{Time: until.Add(-21 * time.Hour), Service: "/api", Kind: "sse", Status: 200, Outcome: "completed", DurationNS: int64(time.Hour)},
		{Time: until.Add(-time.Minute), Service: "/web", ClientIP: "10.0.0.1", Kind: "websocket", Status: 101, Outcome: "completed", DurationNS: int64(time.Hour)},
		{Time: until, Service: "/future", Kind: "http", Status: 500, Outcome: "failed"},
	}
	for i, r := range records {
		r.RequestID = fmt.Sprint(i)
		r.RunID = "run"
		if err := store.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	q := MonitorQuery{Minutes: 1440, Until: until}
	v, err := storedMonitoring(store, q, until)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Stored || v.BucketMinutes != 60 || v.Metrics.Ended != 4 || v.Metrics.Errors5 != 1 || v.Metrics.P95 == nil || *v.Metrics.P95 > 3 || v.Metrics.Incoming != 0 || v.Metrics.Active != 0 || v.DetailCount != 4 {
		t.Fatalf("bad totals: %+v", v)
	}
	if len(v.Points) != 25 || v.Points[0].Observed || v.Records[0].Prefix != "/web" || v.Records[0].Source != "" {
		t.Fatal("missing intervals or fabricated legacy metadata")
	}
	q.Service = "/web"
	q.Client = "10.0.0.2"
	q.Outcome = "failed"
	q.Kind = "http"
	q.Error = "upstream_5xx"
	f, err := storedMonitoring(store, q, until)
	if err != nil || f.Metrics.Ended != 1 || f.DetailCount != 1 || f.Records[0].Status != 503 {
		t.Fatalf("filtered: %+v %v", f, err)
	}
	q = MonitorQuery{Minutes: 10080, Until: until, Client: "unknown"}
	week, err := storedMonitoring(store, q, until)
	if err != nil || week.BucketMinutes != 360 || week.Metrics.Ended != 1 || week.DetailCount != 1 {
		t.Fatalf("week: %+v %v", week, err)
	}
	q = MonitorQuery{Minutes: 1440, Until: until, Minute: until.Add(-time.Hour).Truncate(time.Hour).Unix() / 60}
	part, err := storedMonitoring(store, q, until)
	if err != nil || len(part.Points) != 1 {
		t.Fatalf("bucket: %+v %v", part, err)
	}
	if _, err = storedMonitoring(store, MonitorQuery{Minutes: 60}, until); err == nil {
		t.Fatal("unbounded input accepted")
	}
	if _, err = (&Manager{}).StoredRequestMonitoring(MonitorQuery{Minutes: 1440}); err == nil {
		t.Fatal("missing store accepted")
	}
}
func TestStoredMonitoringCursorPaginationAcrossRestarts(t *testing.T) {
	root := t.TempDir()
	store, _ := monitorstore.Open(root)
	until := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	// Deliberately append out of timestamp order and use tied timestamps.
	for i := 119; i >= 0; i-- {
		r := monitorstore.Record{Time: until.Add(-time.Duration(i/3+1) * time.Minute), RequestID: fmt.Sprintf("%032d", i), RunID: fmt.Sprintf("run-%d", i%2), Service: "/web", Status: 200, Kind: "http", Outcome: "completed"}
		if err := store.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	reopened, _ := monitorstore.Open(root)
	q := MonitorQuery{Minutes: 1440, Until: until}
	seen := map[string]bool{}
	var previous *MonitorCursor
	pages := 0
	for {
		v, err := storedMonitoring(reopened, q, until)
		if err != nil || v.DetailCount != 120 || len(v.Records) > 50 {
			t.Fatalf("page: %+v %v", v, err)
		}
		for _, r := range v.Records {
			key := r.RunID + r.RequestID
			if seen[key] {
				t.Fatal("duplicate across pages")
			}
			seen[key] = true
			cursor := cursorFor(r)
			if previous != nil && !cursorBefore(cursor, *previous) {
				t.Fatal("not chronological")
			}
			previous = &cursor
		}
		pages++
		if v.NextCursor == nil {
			break
		}
		q.Before = v.NextCursor
	}
	if len(seen) != 120 || pages != 3 {
		t.Fatalf("lost records: %d in %d pages", len(seen), pages)
	}
	// Both the window and the catalog are reconstructed from disk, not memory.
	manager := &Manager{}
	if err := manager.EnableHistory(root); err != nil {
		t.Fatal(err)
	}
	defer manager.history.close()
	got, err := manager.StoredRequestMonitoring(MonitorQuery{Minutes: 10080, Until: until})
	if err != nil || got.DetailCount != 120 {
		t.Fatalf("reopen: %+v %v", got, err)
	}
}
