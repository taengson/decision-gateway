package monitorstore

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanSnapshotsSourceWithoutBlockingAppend(t *testing.T) {
	root := t.TempDir()
	store, _ := Open(root)
	at := time.Date(2026, 12, 2, 23, 59, 0, 0, time.UTC)
	for _, v := range []time.Time{at.Add(-time.Second), at, at.Add(time.Minute)} {
		if err := store.Append(Record{Time: v, Service: "/web"}); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	err := store.Scan(at, at.Add(time.Minute), func(r Record) {
		n++
		if err := store.Append(Record{Time: at.Add(time.Second)}); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil || n != 1 {
		t.Fatalf("scan boundary/snapshot: %d %v", n, err)
	}
	path := filepath.Join(root, partition(at), "requests-23.jsonl")
	f, _ := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	f.WriteString("{bad\n")
	f.Close()
	if err := store.Scan(at, at.Add(time.Minute), func(Record) {}); err == nil {
		t.Fatal("corruption hidden")
	}
	if err := store.Scan(at, at.Add(9*24*time.Hour), func(Record) {}); err == nil {
		t.Fatal("unbounded scan accepted")
	}
}
