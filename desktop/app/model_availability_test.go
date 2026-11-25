package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestModelAvailability(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		reachable  bool
		count      int
	}{
		{"model ready", `{"models":[{"name":"vllm-sr/Decision-2.0-Kai-0.6B"}]}`, 200, true, 1},
		{"empty list", `{"models":[]}`, 200, true, 0},
		{"invalid response", `{}`, 200, false, 0},
		{"server error", `{"models":[]}`, 503, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			result := checkModelAvailability(server.Client(), server.URL)
			if result.Reachable != tc.reachable || len(result.Models) != tc.count {
				t.Fatalf("result: %+v", result)
			}
		})
	}
}
