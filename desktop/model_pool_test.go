package desktop

import (
	"os"
	"path/filepath"
	"testing"

	gatewayconfig "decision-gateway/internal/config"
)

func TestModelPoolsPreservedAndReferencesValidated(t *testing.T) {
	c := NewConfig()
	c.Mappings = []Mapping{{Prefix: "/llm", Type: "api", TargetURL: "http://192.168.1.10:8000", ModelAliases: []gatewayconfig.ModelAlias{{Alias: "fast", Model: "model-a"}}}}
	c.ModelPools = []gatewayconfig.ModelPool{{Prefix: "/models", Candidates: []gatewayconfig.PoolCandidate{{Service: "/llm", Alias: "fast"}}}}
	data, err := encode(c)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	imported, err := Import(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(imported.ModelPools) != 1 || imported.ModelPools[0].Candidates[0].Alias != "fast" || len(MappingIssues(imported)) != 0 {
		t.Fatalf("invalid round trip: %+v", imported)
	}
	imported.Mappings[0].ModelAliases = nil
	issues := MappingIssues(imported)
	if len(issues) != 1 || issues[0].Field != "model_pools" {
		t.Fatalf("missing reference was accepted: %+v", issues)
	}
}
