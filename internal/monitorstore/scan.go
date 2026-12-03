package monitorstore

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Scan visits completed requests in [since, until), without retaining raw logs.
// Capture each file's complete length under the writer lock, then release it so
// historical queries do not block appends while decoding old records.
func (s *Store) Scan(since, until time.Time, visit func(Record)) error {
	if since.IsZero() || !since.Before(until) || until.Sub(since) > 8*24*time.Hour {
		return errors.New("invalid monitoring range")
	}
	for hour := since.UTC().Truncate(time.Hour); hour.Before(until); hour = hour.Add(time.Hour) {
		path := filepath.Join(s.root, partition(hour), "requests-"+hourName(hour)+".jsonl")
		s.mu.Lock()
		f, err := os.Open(path)
		var size int64
		if err == nil {
			var info os.FileInfo
			info, err = f.Stat()
			if err == nil {
				size = info.Size()
			}
		}
		s.mu.Unlock()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			if f != nil {
				f.Close()
			}
			return err
		}
		scanner := bufio.NewScanner(io.LimitReader(f, size))
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		for scanner.Scan() {
			var r Record
			if json.Unmarshal(scanner.Bytes(), &r) != nil || r.Time.IsZero() || r.DurationNS < 0 {
				f.Close()
				return errors.New("invalid monitoring record")
			}
			if !r.Time.Before(since) && r.Time.Before(until) {
				visit(r)
			}
		}
		scanErr := scanner.Err()
		closeErr := f.Close()
		if scanErr != nil {
			return scanErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
