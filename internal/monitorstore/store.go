// Package monitorstore provides bounded, date-partitioned monitoring storage.
package monitorstore

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Record is deliberately an allowlist: URLs, headers, bodies and credentials
// are not accepted by the storage API.
type Record struct {
	Source       string    `json:"status_source,omitempty"`
	Connect      *int64    `json:"connect_ns,omitempty"`
	TLS          *int64    `json:"tls_ns,omitempty"`
	TTFB         *int64    `json:"upstream_ttfb_ns,omitempty"`
	Time         time.Time `json:"time"`
	Started      time.Time `json:"started_at"`
	RequestID    string    `json:"request_id"`
	RunID        string    `json:"run_id"`
	Service      string    `json:"service"`
	ClientIP     string    `json:"client_ip,omitempty"`
	Model        string    `json:"model,omitempty"`
	ModelAlias   string    `json:"model_alias,omitempty"`
	UsageKnown   bool      `json:"usage_known,omitempty"`
	InputTokens  uint64    `json:"input_tokens,omitempty"`
	OutputTokens uint64    `json:"output_tokens,omitempty"`
	TotalTokens  uint64    `json:"total_tokens,omitempty"`
	Method       string    `json:"method"`
	Kind         string    `json:"kind"`
	Status       int       `json:"status,omitempty"`
	Outcome      string    `json:"outcome"`
	ErrorCode    string    `json:"error_code,omitempty"`
	Stage        string    `json:"stage,omitempty"`
	DurationNS   int64     `json:"duration_ns"`
}

type Summary struct {
	Hour      time.Time  `json:"hour"`
	Ended     uint64     `json:"ended"`
	Known     uint64     `json:"known"`
	Errors4   uint64     `json:"errors4"`
	Errors5   uint64     `json:"errors5"`
	Histogram [96]uint64 `json:"histogram"`
}

// Store is confined to the provided root; all partition names are generated
// from UTC timestamps. A single owner must serialize access to a root.
type Store struct {
	mu   sync.Mutex
	root string
}

func Open(root string) (*Store, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("log root must be absolute")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	return &Store{root: root}, nil
}
func partition(t time.Time) string { return t.UTC().Format("2006-01-02") }
func hourName(t time.Time) string  { return t.UTC().Format("15") }
func (s *Store) Append(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Time.IsZero() || r.DurationNS < 0 {
		return errors.New("invalid record")
	}
	dir := filepath.Join(s.root, partition(r.Time))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "requests-"+hourName(r.Time)+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(r)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return s.updateIndex(r, path)
}

// SummarizeHour reads only a single UTC hour and returns mergeable latency
// buckets. Errors and malformed trailing records are reported to the caller.
func (s *Store) SummarizeHour(t time.Time) (Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.summarizeHour(t)
}
func (s *Store) summarizeHour(t time.Time) (Summary, error) {
	result := Summary{Hour: t.UTC().Truncate(time.Hour)}
	path := filepath.Join(s.root, partition(t), "requests-"+hourName(t)+".jsonl")
	if info, err := os.Stat(path); err == nil {
		if b, e := os.ReadFile(path + ".summary"); e == nil {
			var index storedSummary
			if json.Unmarshal(b, &index) == nil && index.Size == info.Size() {
				return index.Summary, nil
			}
		}
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		var r Record
		if json.Unmarshal(scanner.Bytes(), &r) != nil {
			return result, errors.New("invalid monitoring record")
		}
		result.Ended++
		if r.Status >= 100 && r.Status <= 599 {
			result.Known++
		}
		if r.Status >= 400 && r.Status < 500 {
			result.Errors4++
		}
		if r.Status >= 500 && r.Status < 600 {
			result.Errors5++
		}
		if r.Kind == "http" && r.Outcome != "interrupted" && r.DurationNS >= 0 {
			index := 0
			if r.DurationNS > 100000 {
				index = int(math.Ceil(math.Log(float64(r.DurationNS)/100000) / math.Log(1.2)))
			}
			if index >= len(result.Histogram) {
				index = len(result.Histogram) - 1
			}
			result.Histogram[index]++
		}
	}
	if err := scanner.Err(); err != nil {
		return result, err
	}
	return result, nil
}
func Merge(summaries []Summary) Summary {
	var result Summary
	for _, s := range summaries {
		result.Ended += s.Ended
		result.Known += s.Known
		result.Errors4 += s.Errors4
		result.Errors5 += s.Errors5
		for i, n := range s.Histogram {
			result.Histogram[i] += n
		}
	}
	return result
}

// Dates lists only valid date directories; names are never accepted as paths.
func (s *Store) Dates() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, err
	}
	var dates []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		parsed, err := time.Parse("2006-01-02", entry.Name())
		if err == nil && partition(parsed) == entry.Name() {
			dates = append(dates, entry.Name())
		}
	}
	sort.Strings(dates)
	return dates, nil
}
func (s Summary) String() string {
	return fmt.Sprintf("%s: %d requests", s.Hour.Format(time.RFC3339), s.Ended)
}

// ReadHour returns a bounded page from one UTC hour. Records are in append order.
func (s *Store) ReadHour(t time.Time, offset, limit int) ([]Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if offset < 0 || limit < 1 || limit > 100 {
		return nil, false, errors.New("invalid page")
	}
	f, err := os.Open(filepath.Join(s.root, partition(t), "requests-"+hourName(t)+".jsonl"))
	if os.IsNotExist(err) {
		return []Record{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	records := []Record{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	i := 0
	for scanner.Scan() {
		if i >= offset && len(records) < limit {
			var r Record
			if json.Unmarshal(scanner.Bytes(), &r) != nil {
				return nil, false, errors.New("invalid monitoring record")
			}
			records = append(records, r)
		} else if i >= offset+limit {
			return records, true, nil
		}
		i++
	}
	return records, false, scanner.Err()
}

type storedSummary struct {
	Size    int64   `json:"size"`
	Summary Summary `json:"summary"`
}

func (s *Store) updateIndex(r Record, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	// Rebuild only the affected hour if an interrupted write left a stale index.
	var summary Summary
	b, err := os.ReadFile(path + ".summary")
	var prior storedSummary
	encoded, _ := json.Marshal(r)
	previousSize := info.Size() - int64(len(encoded)+1)
	if err == nil && json.Unmarshal(b, &prior) == nil && prior.Size == previousSize {
		summary = prior.Summary
		summary.Ended++
		if r.Status >= 100 && r.Status <= 599 {
			summary.Known++
		}
		if r.Status >= 400 && r.Status < 500 {
			summary.Errors4++
		}
		if r.Status >= 500 && r.Status < 600 {
			summary.Errors5++
		}
		if r.Kind == "http" && r.Outcome != "interrupted" {
			i := 0
			if r.DurationNS > 100000 {
				i = int(math.Ceil(math.Log(float64(r.DurationNS)/100000) / math.Log(1.2)))
			}
			if i >= 96 {
				i = 95
			}
			summary.Histogram[i]++
		}
	} else {
		summary, err = s.summarizeHour(r.Time)
		if err != nil {
			return err
		}
	}
	data, err := json.Marshal(storedSummary{Size: info.Size(), Summary: summary})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".summary-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(data)
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path+".summary")
}
