package config

import "testing"

func TestValidateModelPools(t *testing.T) {
	inactive := false
	mappings := []Mapping{{Prefix: "/one", Type: "api", ModelAliases: []ModelAlias{{Alias: "first", Model: "a"}, {Alias: "auto", Model: "x"}}}, {Prefix: "/two", Type: "api", ModelAliases: []ModelAlias{{Alias: "second", Model: "b"}, {Alias: "first", Model: "c"}}}, {Prefix: "/off", Type: "api", Active: &inactive, ModelAliases: []ModelAlias{{Alias: "off", Model: "c"}}}}
	good := ModelPool{Prefix: "/models", Candidates: []PoolCandidate{{Service: "/one", Alias: "first"}, {Service: "/two", Alias: "second"}}}
	cases := []struct {
		name  string
		pools []ModelPool
		valid bool
	}{
		{"valid", []ModelPool{good}, true},
		{"service overlap", []ModelPool{{Prefix: "/one/child", Candidates: good.Candidates}}, false},
		{"parent overlap", []ModelPool{{Prefix: "/two", Candidates: good.Candidates}}, false},
		{"pool overlap", []ModelPool{good, {Prefix: "/models/sub", Candidates: good.Candidates}}, false},
		{"reserved path", []ModelPool{{Prefix: "/__gateway/test", Candidates: good.Candidates}}, false},
		{"no candidates", []ModelPool{{Prefix: "/models"}}, false},
		{"inactive", []ModelPool{{Prefix: "/models", Candidates: []PoolCandidate{{Service: "/off", Alias: "off"}}}}, false},
		{"missing", []ModelPool{{Prefix: "/models", Candidates: []PoolCandidate{{Service: "/one", Alias: "gone"}}}}, false},
		{"duplicate", []ModelPool{{Prefix: "/models", Candidates: []PoolCandidate{{Service: "/one", Alias: "first"}, {Service: "/two", Alias: "first"}}}}, false},
		{"reserved alias", []ModelPool{{Prefix: "/models", Candidates: []PoolCandidate{{Service: "/one", Alias: "auto"}}}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateModelPools(tc.pools, mappings); (err == nil) != tc.valid {
				t.Fatalf("validation error: %v", err)
			}
		})
	}
}
