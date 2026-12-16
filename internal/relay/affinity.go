package relay

import (
	"decision-gateway/internal/config"
	"errors"
	"sort"
	"sync"
	"time"
)

const maxAffinityEntries = 10000

type affinityKey struct{ pool, ip string }
type affinityEntry struct {
	candidate int
	active    int
	lastEnd   time.Time
	reset     bool
	fallback  bool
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
type affinityTable struct {
	mu      sync.Mutex
	entries map[affinityKey]*affinityEntry
	next    map[string]int
	now     func() time.Time
}

func newAffinityTable() *affinityTable {
	return &affinityTable{entries: make(map[affinityKey]*affinityEntry), next: make(map[string]int), now: time.Now}
}
func affinityDuration(pool config.ModelPool) time.Duration {
	n := pool.AffinityMinutes
	if n == 0 {
		n = 10
	}
	return time.Duration(n) * time.Minute
}
func (a *affinityTable) acquire(pool config.ModelPool, ip string) (int, func(), error) {
	available := make([]bool, len(pool.Candidates))
	for i := range available {
		available[i] = true
	}
	return a.acquireAvailable(pool, ip, available)
}

func (a *affinityTable) acquireAvailable(pool config.ModelPool, ip string, available []bool) (int, func(), error) {
	return a.acquireWithLoads(pool, ip, available, nil)
}

func (a *affinityTable) acquireWithLoads(pool config.ModelPool, ip string, available []bool, loads []CandidateLoad) (int, func(), error) {
	if ip == "" {
		return 0, nil, errors.New("client IP unavailable")
	}
	if len(pool.Candidates) == 0 || len(available) != len(pool.Candidates) {
		return 0, nil, errors.New("no model candidates available")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	key := affinityKey{pool.Prefix, ip}
	e := a.entries[key]
	if e != nil && e.active == 0 && (e.reset || !now.Before(e.lastEnd.Add(affinityDuration(pool)))) {
		delete(a.entries, key)
		e = nil
	}
	if e == nil {
		if len(a.entries) >= maxAffinityEntries {
			return 0, nil, errors.New("model assignment capacity reached")
		}
		index := selectCandidate(a.next[pool.Prefix], available, loads)
		if index < 0 {
			return 0, nil, errors.New("no healthy model candidates available")
		}
		a.next[pool.Prefix] = (index + 1) % len(pool.Candidates)
		e = &affinityEntry{candidate: index, fallback: len(loads) == len(available) && loads[index].Status != "ok"}
		a.entries[key] = e
	} else if !available[e.candidate] {
		if e.active > 0 {
			return 0, nil, errors.New("assigned model is unavailable while requests are active")
		}
		index := selectCandidate(e.candidate+1, available, loads)
		if index < 0 {
			return 0, nil, errors.New("no healthy model candidates available")
		}
		e.candidate = index
		e.fallback = len(loads) == len(available) && loads[index].Status != "ok"
		a.next[pool.Prefix] = (index + 1) % len(pool.Candidates)
	}
	e.active++
	return e.candidate, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		e.active--
		if e.active == 0 {
			e.lastEnd = a.now()
		}
	}, nil
}

func selectCandidate(start int, available []bool, loads []CandidateLoad) int {
	best := -1
	if len(loads) == len(available) {
		for i, load := range loads {
			if available[i] && load.Status == "ok" && (best < 0 || load.Running+load.Waiting < loads[best].Running+loads[best].Waiting) {
				best = i
			}
		}
	}
	if best >= 0 {
		return best
	}
	return nextAvailable(start, available)
}

func nextAvailable(start int, available []bool) int {
	for offset := range available {
		index := (start + offset) % len(available)
		if available[index] {
			return index
		}
	}
	return -1
}

func (a *affinityTable) snapshot(pools []config.ModelPool) []PoolAssignment {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	poolByPrefix := make(map[string]config.ModelPool, len(pools))
	for _, pool := range pools {
		poolByPrefix[pool.Prefix] = pool
	}
	result := make([]PoolAssignment, 0, len(a.entries))
	for key, entry := range a.entries {
		pool, ok := poolByPrefix[key.pool]
		if !ok || entry.candidate < 0 || entry.candidate >= len(pool.Candidates) {
			continue
		}
		if entry.active == 0 && (entry.reset || !now.Before(entry.lastEnd.Add(affinityDuration(pool)))) {
			delete(a.entries, key)
			continue
		}
		candidate := pool.Candidates[entry.candidate]
		assignment := PoolAssignment{Pool: key.pool, ClientIP: key.ip, Service: candidate.Service, Alias: candidate.Alias, Active: entry.active, ResetPending: entry.reset, Fallback: entry.fallback}
		if entry.active == 0 {
			expires := entry.lastEnd.Add(affinityDuration(pool))
			assignment.ExpiresAt = &expires
		}
		result = append(result, assignment)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Pool != result[j].Pool {
			return result[i].Pool < result[j].Pool
		}
		return result[i].ClientIP < result[j].ClientIP
	})
	return result
}

func (a *affinityTable) resetPool(prefix string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, entry := range a.entries {
		if key.pool != prefix {
			continue
		}
		if entry.active == 0 {
			delete(a.entries, key)
		} else {
			entry.reset = true
		}
	}
}
func (a *affinityTable) sweep(pools []config.ModelPool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	durations := make(map[string]time.Duration, len(pools))
	for _, p := range pools {
		durations[p.Prefix] = affinityDuration(p)
	}
	for k, e := range a.entries {
		if e.active == 0 && !now.Before(e.lastEnd.Add(durations[k.pool])) {
			delete(a.entries, k)
		}
	}
}
