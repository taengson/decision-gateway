package relay

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"decision-gateway/internal/config"
)

type CandidateLoad struct {
	Service   string  `json:"service"`
	Alias     string  `json:"alias"`
	Available bool    `json:"available"`
	Status    string  `json:"status"`
	Running   float64 `json:"running"`
	Waiting   float64 `json:"waiting"`
}

var modelMetricLabel = regexp.MustCompile(`(?:^|,)\s*model_name="((?:\\.|[^"\\])*)"`)

func (g *Gateway) poolLoads(pool config.ModelPool, available []bool) []CandidateLoad {
	results := make([]CandidateLoad, len(pool.Candidates))
	jobs := make(chan int)
	var workers sync.WaitGroup
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	for n := 0; n < min(4, len(results)); n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				c := pool.Candidates[i]
				results[i] = CandidateLoad{Service: c.Service, Alias: c.Alias, Available: available[i], Status: "unavailable"}
				if available[i] {
					results[i] = g.candidateLoad(ctx, c)
				}
			}
		}()
	}
	for i := range results {
		results[i] = CandidateLoad{Service: pool.Candidates[i].Service, Alias: pool.Candidates[i].Alias, Available: available[i], Status: "timeout"}
	}
	for i := range results {
		select {
		case jobs <- i:
		case <-ctx.Done():
			close(jobs)
			workers.Wait()
			return results
		}
	}
	close(jobs)
	workers.Wait()
	return results
}

func (g *Gateway) candidateLoad(parent context.Context, c config.PoolCandidate) CandidateLoad {
	result := CandidateLoad{Service: c.Service, Alias: c.Alias, Available: true, Status: "unknown"}
	var mapping *config.Mapping
	for i := range g.mappings {
		if g.mappings[i].Prefix == c.Service {
			mapping = &g.mappings[i]
			break
		}
	}
	if mapping == nil || mapping.Target == nil {
		return result
	}
	model := modelNameForAlias(*mapping, c.Alias)
	target := *mapping.Target
	target.Path = strings.TrimSuffix(target.Path, "/") + "/metrics"
	target.RawPath = ""
	target.RawQuery = ""
	target.Fragment = ""
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return result
	}
	if mapping.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+mapping.APIKey)
	}
	resp, err := g.apiTransport.RoundTrip(req)
	if err != nil {
		result.Status = "failed"
		return result
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 405 || resp.StatusCode == 501 {
		result.Status = "unsupported"
		return result
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		result.Status = fmt.Sprintf("http_%d", resp.StatusCode)
		return result
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 {
		result.Status = "failed"
		return result
	}
	foundRunning, foundWaiting, sawMetric := false, false, false
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		metric := fields[0]
		index := strings.IndexByte(metric, '{')
		name := metric
		labels := ""
		if index >= 0 {
			name = metric[:index]
			labels = strings.TrimSuffix(metric[index+1:], "}")
		}
		if name != "vllm:num_requests_running" && name != "vllm:num_requests_waiting" {
			continue
		}
		sawMetric = true
		match := modelMetricLabel.FindStringSubmatch(labels)
		if len(match) != 2 {
			continue
		}
		label, err := strconv.Unquote("\"" + match[1] + "\"")
		if err != nil || label != model {
			continue
		}
		value, err := strconv.ParseFloat(fields[1], 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			continue
		}
		if name == "vllm:num_requests_running" {
			result.Running += value
			foundRunning = true
		} else {
			result.Waiting += value
			foundWaiting = true
		}
	}
	if foundRunning && foundWaiting {
		result.Status = "ok"
	} else if sawMetric {
		result.Status = "failed"
	} else {
		result.Status = "unsupported"
	}
	return result
}

func (g *Gateway) PoolLoads(prefix string) ([]CandidateLoad, error) {
	for _, p := range g.pools {
		if p.Prefix == prefix {
			return g.poolLoads(p, g.availablePoolCandidates(p)), nil
		}
	}
	return nil, fmt.Errorf("pool not found")
}

// CandidateLoad checks only a model belonging to a configured, active API service.
func (g *Gateway) CandidateLoad(service, alias string) CandidateLoad {
	candidate := config.PoolCandidate{Service: service, Alias: alias}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	for _, mapping := range g.mappings {
		if mapping.Prefix == service && mapping.Type == "api" && (mapping.Active == nil || *mapping.Active) && modelNameForAlias(mapping, alias) != "" {
			if g.candidateAvailable(ctx, candidate) {
				return g.candidateLoad(ctx, candidate)
			}
			return CandidateLoad{Service: service, Alias: alias, Status: "unavailable"}
		}
	}
	return CandidateLoad{Service: service, Alias: alias, Status: "not_configured"}
}
