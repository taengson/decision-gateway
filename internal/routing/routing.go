package routing

import (
	"decision-gateway/internal/config"
	"strings"
)

// Decide only examines the public path and the registered prefix table.
func Decide(path string, mappings []config.Mapping) string {
	for _, m := range mappings {
		if path == m.Prefix || strings.HasPrefix(path, m.Prefix+"/") {
			return m.ID
		}
	}
	return ""
}
