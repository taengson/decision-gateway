package relay

import (
	"decision-gateway/internal/config"
	"sync"
	"testing"
	"time"
)

func TestAffinityDistributionAndExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	table := newAffinityTable()
	table.now = func() time.Time { return now }
	pool := config.ModelPool{Prefix: "/models", AffinityMinutes: 5, Candidates: []config.PoolCandidate{{Alias: "a"}, {Alias: "b"}}}
	get := func(ip string) (int, func()) {
		t.Helper()
		n, done, err := table.acquire(pool, ip)
		if err != nil {
			t.Fatal(err)
		}
		return n, done
	}
	a, done := get("1")
	b, doneB := get("2")
	if a != 0 || b != 1 {
		t.Fatalf("round robin: %d %d", a, b)
	}
	doneB()
	now = now.Add(10 * time.Minute)
	again, doneAgain := get("1")
	if again != a {
		t.Fatal("active request expired")
	}
	done()
	doneAgain()
	now = now.Add(4 * time.Minute)
	same, finish := get("1")
	if same != a {
		t.Fatal("idle entry expired early")
	}
	finish()
	now = now.Add(5 * time.Minute)
	next, finish := get("1")
	if next != 0 {
		t.Fatalf("expired selection: %d", next)
	}
	finish()
	if _, _, err := table.acquire(pool, ""); err == nil {
		t.Fatal("missing IP accepted")
	}
}
func TestAffinityConcurrentSameIP(t *testing.T) {
	table := newAffinityTable()
	pool := config.ModelPool{Prefix: "/models", Candidates: []config.PoolCandidate{{Alias: "a"}, {Alias: "b"}}}
	var wg sync.WaitGroup
	results := make(chan int, 64)
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, release, err := table.acquire(pool, "192.0.2.1")
			if err != nil {
				t.Error(err)
				return
			}
			results <- n
			release()
		}()
	}
	wg.Wait()
	close(results)
	for n := range results {
		if n != 0 {
			t.Fatalf("different candidate %d", n)
		}
	}
}

func TestAffinitySnapshotAndResetAfterActiveRequests(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	table := newAffinityTable()
	table.now = func() time.Time { return now }
	pool := config.ModelPool{Prefix: "/models", Candidates: []config.PoolCandidate{{Service: "/one", Alias: "a"}, {Service: "/two", Alias: "b"}}}
	index, release, err := table.acquire(pool, "192.0.2.10")
	if err != nil || index != 0 {
		t.Fatalf("first assignment = %d, %v", index, err)
	}
	assignments := table.snapshot([]config.ModelPool{pool})
	if len(assignments) != 1 || assignments[0].ClientIP != "192.0.2.10" || assignments[0].Alias != "a" || assignments[0].Active != 1 {
		t.Fatalf("unexpected active snapshot: %+v", assignments)
	}
	table.resetPool(pool.Prefix)
	assignments = table.snapshot([]config.ModelPool{pool})
	if len(assignments) != 1 || !assignments[0].ResetPending {
		t.Fatalf("active reset should be deferred: %+v", assignments)
	}
	release()
	if got := table.snapshot([]config.ModelPool{pool}); len(got) != 0 {
		t.Fatalf("reset assignment remained after requests ended: %+v", got)
	}
	index, release, err = table.acquire(pool, "192.0.2.10")
	if err != nil || index != 1 {
		t.Fatalf("assignment after reset = %d, %v", index, err)
	}
	release()
}
