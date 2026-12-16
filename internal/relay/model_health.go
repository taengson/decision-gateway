package relay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"decision-gateway/internal/config"
)

const (
	modelHealthTimeout = 2 * time.Second
	modelHealthTTL     = 2 * time.Second
	modelHealthLimit   = 1 << 20
	modelHealthWorkers = 4
)

type modelHealthKey struct {
	service string
	model   string
}

type modelHealthResult struct {
	available bool
	checkedAt time.Time
	checking  chan struct{}
}

type modelHealthCache struct {
	mu      sync.Mutex
	results map[modelHealthKey]modelHealthResult
}

func newModelHealthCache() *modelHealthCache {
	return &modelHealthCache{results: make(map[modelHealthKey]modelHealthResult)}
}

func (g *Gateway) availablePoolCandidates(pool config.ModelPool) []bool {
	available := make([]bool, len(pool.Candidates))
	if len(available) == 0 {
		return available
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	indices := make(chan int)
	var workers sync.WaitGroup
	workerCount := min(modelHealthWorkers, len(pool.Candidates))
	for range workerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range indices {
				candidate := pool.Candidates[index]
				available[index] = g.candidateAvailable(ctx, candidate)
			}
		}()
	}
	for i := range pool.Candidates {
		select {
		case indices <- i:
		case <-ctx.Done():
			close(indices)
			workers.Wait()
			return available
		}
	}
	close(indices)
	workers.Wait()
	return available
}

func (g *Gateway) candidateAvailable(parent context.Context, candidate config.PoolCandidate) bool {
	var mapping *config.Mapping
	for i := range g.mappings {
		if g.mappings[i].Prefix == candidate.Service {
			mapping = &g.mappings[i]
			break
		}
	}
	if mapping == nil || mapping.Target == nil {
		return false
	}
	key := modelHealthKey{service: candidate.Service, model: modelNameForAlias(*mapping, candidate.Alias)}
	if key.model == "" {
		return false
	}
	for {
		g.health.mu.Lock()
		result := g.health.results[key]
		if result.checking != nil {
			checking := result.checking
			g.health.mu.Unlock()
			select {
			case <-checking:
				continue
			case <-parent.Done():
				return false
			}
		}
		if !result.checkedAt.IsZero() && time.Since(result.checkedAt) < modelHealthTTL {
			g.health.mu.Unlock()
			return result.available
		}
		checking := make(chan struct{})
		g.health.results[key] = modelHealthResult{checking: checking}
		g.health.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), modelHealthTimeout)
		available := g.probeModel(ctx, *mapping, key.model)
		cancel()

		g.health.mu.Lock()
		g.health.results[key] = modelHealthResult{available: available, checkedAt: time.Now()}
		close(checking)
		g.health.mu.Unlock()
		return available
	}
}

func modelNameForAlias(mapping config.Mapping, alias string) string {
	for _, item := range mapping.ModelAliases {
		if item.Alias == alias {
			return item.Model
		}
	}
	return ""
}

func (g *Gateway) probeModel(ctx context.Context, mapping config.Mapping, expectedModel string) bool {
	if mapping.Target == nil {
		return false
	}
	target := *mapping.Target
	target.Path = strings.TrimSuffix(target.Path, "/") + "/v1/models"
	target.RawPath = ""
	target.RawQuery = ""
	target.Fragment = ""
	if target.Path == "" {
		target.Path = "/v1/models"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/json")
	if mapping.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+mapping.APIKey)
	}
	response, err := g.apiTransport.RoundTrip(req)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, modelHealthLimit+1))
	if err != nil || len(body) > modelHealthLimit {
		return false
	}
	var modelList struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &modelList) != nil {
		return false
	}
	for _, model := range modelList.Data {
		if model.ID == expectedModel {
			return true
		}
	}
	return false
}
