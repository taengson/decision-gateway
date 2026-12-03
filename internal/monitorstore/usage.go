package monitorstore

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type UsageCount struct {
	Service  string `json:"service"`
	ClientIP string `json:"client_ip,omitempty"`
	Count    uint64 `json:"count"`
}
type UsageHour struct {
	Hour     time.Time         `json:"hour"`
	Services map[string]uint64 `json:"services"`
}
type usageIndex struct {
	Version int          `json:"version"`
	Size    int64        `json:"size"`
	Counts  []UsageCount `json:"counts"`
}

// Usage reads historical records, including those written before usage indexes
// existed. Cached indexes are disposable and invalidated by the source size.
func (s *Store) Usage(t time.Time, network *netip.Prefix) (UsageHour, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := UsageHour{Hour: t.UTC().Truncate(time.Hour), Services: map[string]uint64{}}
	path := filepath.Join(s.root, partition(t), "requests-"+hourName(t)+".jsonl")
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	var index usageIndex
	cached, cacheErr := os.ReadFile(path + ".usage")
	if cacheErr != nil || json.Unmarshal(cached, &index) != nil || index.Version != 1 || index.Size != info.Size() {
		index = usageIndex{Version: 1, Size: info.Size()}
		f, err := os.Open(path)
		if err != nil {
			return result, err
		}
		counts := map[[2]string]uint64{}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		for scanner.Scan() {
			var r Record
			if json.Unmarshal(scanner.Bytes(), &r) != nil {
				f.Close()
				return result, errors.New("invalid monitoring record")
			}
			counts[[2]string{r.Service, r.ClientIP}]++
		}
		scanErr := scanner.Err()
		closeErr := f.Close()
		if scanErr != nil {
			return result, scanErr
		}
		if closeErr != nil {
			return result, closeErr
		}
		for key, n := range counts {
			index.Counts = append(index.Counts, UsageCount{Service: key[0], ClientIP: key[1], Count: n})
		}
		sort.Slice(index.Counts, func(i, j int) bool {
			a, b := index.Counts[i], index.Counts[j]
			if a.Service == b.Service {
				return a.ClientIP < b.ClientIP
			}
			return a.Service < b.Service
		})
		// Failure to cache does not hide readable request records.
		if data, err := json.Marshal(index); err == nil {
			_ = writeUsageIndex(path+".usage", data)
		}
	}
	for _, count := range index.Counts {
		if network != nil {
			ip, err := netip.ParseAddr(count.ClientIP)
			if err != nil || !network.Contains(ip.Unmap()) {
				continue
			}
		}
		result.Services[count.Service] += count.Count
	}
	return result, nil
}
func writeUsageIndex(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".usage-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
