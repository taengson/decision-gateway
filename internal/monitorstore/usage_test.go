package monitorstore

import (
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestUsageNetworksCacheAndLegacyLogs(t *testing.T) {
	root := t.TempDir()
	store, _ := Open(root)
	at := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	records := []Record{
		{Time: at, Service: "/web", ClientIP: "192.168.10.1"},
		{Time: at, Service: "/web", ClientIP: "192.168.10.255"},
		{Time: at, Service: "/api", ClientIP: "192.168.11.1"},
		{Time: at, Service: "/api", ClientIP: "::ffff:192.168.10.2"},
		{Time: at, Service: "/web", ClientIP: ""},
	}
	for _, r := range records {
		if err := store.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	// No usage index exists yet, as with logs created by the previous version.
	all, err := store.Usage(at, nil)
	if err != nil || all.Services["/web"] != 3 || all.Services["/api"] != 2 {
		t.Fatalf("all: %+v %v", all, err)
	}
	network := netip.MustParsePrefix("192.168.10.0/24")
	filtered, err := store.Usage(at, &network)
	if err != nil || filtered.Services["/web"] != 2 || filtered.Services["/api"] != 1 {
		t.Fatalf("filtered: %+v %v", filtered, err)
	}
	if err := store.Append(Record{Time: at, Service: "/api", ClientIP: "192.168.10.3"}); err != nil {
		t.Fatal(err)
	}
	filtered, err = store.Usage(at, &network)
	if err != nil || filtered.Services["/api"] != 2 {
		t.Fatalf("stale cache: %+v %v", filtered, err)
	}
	cache := filepath.Join(root, partition(at), "requests-00.jsonl.usage")
	if info, err := os.Stat(cache); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("cache permissions: %v", err)
	}
	if err := os.WriteFile(cache, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened, _ := Open(root)
	filtered, err = reopened.Usage(at, &network)
	if err != nil || filtered.Services["/api"] != 2 {
		t.Fatalf("cache recovery: %+v %v", filtered, err)
	}
	empty, err := reopened.Usage(at.Add(time.Hour), nil)
	if err != nil || len(empty.Services) != 0 {
		t.Fatalf("missing hour: %+v %v", empty, err)
	}
	f, _ := os.OpenFile(filepath.Join(root, partition(at), "requests-00.jsonl"), os.O_WRONLY|os.O_APPEND, 0600)
	f.WriteString("{truncated\n")
	f.Close()
	if _, err := reopened.Usage(at, nil); err == nil {
		t.Fatal("corrupt source accepted")
	}
}
