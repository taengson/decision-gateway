package monitorstore

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPartitionAndMerge(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 2, 23, 59, 0, 0, time.UTC)
	second := first.Add(2 * time.Minute)
	for _, r := range []Record{{Time: first, Kind: "http", Status: 503, DurationNS: 2e6}, {Time: second, Kind: "websocket", Status: 101, DurationNS: 7e6}, {Time: second, Kind: "http", Status: 404, DurationNS: 1e6}} {
		if err = s.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	dates, err := s.Dates()
	if err != nil || strings.Join(dates, ",") != "2026-12-02,2026-12-03" {
		t.Fatalf("dates %v %v", dates, err)
	}
	a, err := s.SummarizeHour(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.SummarizeHour(second)
	if err != nil {
		t.Fatal(err)
	}
	total := Merge([]Summary{a, b})
	if total.Ended != 3 || total.Known != 3 || total.Errors4 != 1 || total.Errors5 != 1 {
		t.Fatalf("summary %+v", total)
	}
	var latency uint64
	for _, v := range total.Histogram {
		latency += v
	}
	if latency != 2 {
		t.Fatalf("HTTP histogram %d", latency)
	}
	info, err := os.Stat(filepath.Join(root, "2026-12-02", "requests-23.jsonl"))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("permissions %v", err)
	}
}
func TestInvalidAndCorruptRecords(t *testing.T) {
	root := t.TempDir()
	s, _ := Open(root)
	if s.Append(Record{}) == nil {
		t.Fatal("zero timestamp accepted")
	}
	now := time.Now().UTC()
	if err := s.Append(Record{Time: now}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(root, partition(now), "requests-"+hourName(now)+".jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("{broken\n")
	f.Close()
	if _, err = s.SummarizeHour(now); err == nil {
		t.Fatal("corrupt record silently accepted")
	}
}
