package relay

import (
	"bufio"
	"context"
	"decision-gateway/internal/config"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"testing"
)

func TestSelectCandidateByLoad(t *testing.T) {
	available := []bool{true, true, true}
	cases := []struct {
		name        string
		loads       []CandidateLoad
		start, want int
	}{
		{"idle candidate", []CandidateLoad{{Status: "ok", Running: 2}, {Status: "ok"}, {Status: "ok", Running: 1}}, 0, 1},
		{"fewest requests", []CandidateLoad{{Status: "ok", Running: 2}, {Status: "ok", Running: 1, Waiting: 2}, {Status: "ok", Running: 1}}, 0, 2},
		{"priority tie", []CandidateLoad{{Status: "ok", Running: 1}, {Status: "ok", Running: 1}, {Status: "ok", Running: 2}}, 1, 0},
		{"unknown excluded", []CandidateLoad{{Status: "unknown"}, {Status: "ok", Running: 3}, {Status: "unsupported"}}, 0, 1},
		{"round robin fallback", []CandidateLoad{{Status: "unknown"}, {Status: "unsupported"}, {Status: "failed"}}, 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := selectCandidate(tc.start, available, tc.loads); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCandidateLoadUsesModelMetricsAndKey(t *testing.T) {
	target, err := url.Parse("http://127.0.0.1:12345")
	if err != nil {
		t.Fatal(err)
	}
	gateway := New(&config.Config{Mappings: []config.Mapping{{Prefix: "/llm", Target: target, APIKey: "test-key", ModelAliases: []config.ModelAlias{{Alias: "fast", Model: "model-a"}}}}})
	gotAuth := make(chan string, 1)
	gateway.apiTransport.DialContext = func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			req, err := http.ReadRequest(bufio.NewReader(server))
			if err != nil {
				return
			}
			gotAuth <- req.Header.Get("Authorization")
			body := "vllm:num_requests_running{model_name=\"model-a\",engine=\"0\"} 2\nvllm:num_requests_waiting{model_name=\"model-a\",engine=\"0\"} 1\nvllm:num_requests_running{model_name=\"other\"} 99\n"
			fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
		}()
		return client, nil
	}
	result := gateway.candidateLoad(context.Background(), config.PoolCandidate{Service: "/llm", Alias: "fast"})
	if result.Status != "ok" || result.Running != 2 || result.Waiting != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if value := <-gotAuth; value != "Bearer test-key" {
		t.Fatalf("unexpected authorization: %q", value)
	}
}

func TestCandidateLoadChecksOnlyRequestedModel(t *testing.T) {
	target, err := url.Parse("http://127.0.0.1:12345")
	if err != nil {
		t.Fatal(err)
	}
	gateway := New(&config.Config{Mappings: []config.Mapping{{Prefix: "/llm", Type: "api", Target: target, ModelAliases: []config.ModelAlias{{Alias: "fast", Model: "model-a"}}}}})
	paths := make(chan string, 2)
	gateway.apiTransport.DialContext = func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			req, err := http.ReadRequest(bufio.NewReader(server))
			if err != nil {
				return
			}
			paths <- req.URL.Path
			body := `{"data":[{"id":"model-a"}]}`
			if req.URL.Path == "/metrics" {
				body = "vllm:num_requests_running{model_name=\"model-a\"} 0\nvllm:num_requests_waiting{model_name=\"model-a\"} 2\n"
			}
			fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
		}()
		return client, nil
	}
	result := gateway.CandidateLoad("/llm", "fast")
	if result.Status != "ok" || !result.Available || result.Waiting != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if first, second := <-paths, <-paths; first != "/v1/models" || second != "/metrics" {
		t.Fatalf("unexpected paths %q %q", first, second)
	}
	if got := gateway.CandidateLoad("/unknown", "fast"); got.Status != "not_configured" {
		t.Fatalf("unexpected result: %+v", got)
	}
}
