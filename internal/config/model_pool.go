package config

import (
	"fmt"
	"strings"
)

const (
	ModelPoolSelectionHealthCheck = "health_check"
	ModelPoolSelectionRoundRobin  = "round_robin"
)

// ModelPool exposes aliases from active API mappings under one public prefix.
// SelectionMethod controls candidate health checks for auto requests.
type ModelPool struct {
	Prefix          string          `json:"prefix"`
	Candidates      []PoolCandidate `json:"candidates"`
	AffinityMinutes int             `json:"affinity_minutes,omitempty"`
	SelectionMethod string          `json:"selection_method,omitempty"`
}

type PoolCandidate struct {
	Service string `json:"service"`
	Alias   string `json:"alias"`
}

func ValidateModelPools(pools []ModelPool, mappings []Mapping) error {
	if len(pools) > 100 {
		return fmt.Errorf("too many model pools")
	}
	for i, p := range pools {
		if p.SelectionMethod != "" && p.SelectionMethod != ModelPoolSelectionHealthCheck && p.SelectionMethod != ModelPoolSelectionRoundRobin {
			return fmt.Errorf("model pool %s has invalid selection method %q", p.Prefix, p.SelectionMethod)
		}
		if p.AffinityMinutes != 0 && (p.AffinityMinutes < 1 || p.AffinityMinutes > 55 || (p.AffinityMinutes >= 5 && p.AffinityMinutes%5 != 0)) {
			return fmt.Errorf("model pool %s affinity must be 1 to 4 minutes or 5 to 55 minutes in 5 minute increments", p.Prefix)
		}
		if ValidatePath(p.Prefix) != nil || p.Prefix == "/" || strings.HasSuffix(p.Prefix, "/") || strings.ContainsAny(p.Prefix, "%?#") || p.Prefix == "/__gateway" || strings.HasPrefix(p.Prefix, "/__gateway/") || strings.HasPrefix("/__gateway", p.Prefix+"/") {
			return fmt.Errorf("invalid model pool prefix %q", p.Prefix)
		}
		overlaps := func(other string) bool {
			return p.Prefix == other || strings.HasPrefix(p.Prefix, other+"/") || strings.HasPrefix(other, p.Prefix+"/")
		}
		for _, m := range mappings {
			if overlaps(m.Prefix) {
				return fmt.Errorf("model pool %s overlaps service %s", p.Prefix, m.Prefix)
			}
		}
		for _, other := range pools[:i] {
			if overlaps(other.Prefix) {
				return fmt.Errorf("overlapping model pool prefixes")
			}
		}
		if len(p.Candidates) == 0 || len(p.Candidates) > 100 {
			return fmt.Errorf("model pool %s requires 1 to 100 candidates", p.Prefix)
		}
		seen := map[string]bool{"auto": true}
		for _, candidate := range p.Candidates {
			if seen[candidate.Alias] {
				return fmt.Errorf("model pool %s has duplicate or reserved alias %q", p.Prefix, candidate.Alias)
			}
			found := false
			for _, m := range mappings {
				if m.Prefix != candidate.Service || m.Type != "api" || (m.Active != nil && !*m.Active) {
					continue
				}
				for _, a := range m.ModelAliases {
					if a.Alias == candidate.Alias {
						found = true
						break
					}
				}
			}
			if !found {
				return fmt.Errorf("model pool %s references missing or inactive service alias %s: %s", p.Prefix, candidate.Service, candidate.Alias)
			}
			seen[candidate.Alias] = true
		}
	}
	return nil
}
