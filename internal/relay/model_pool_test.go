package relay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"decision-gateway/internal/events"
	"decision-gateway/internal/relay"
)

func TestModelPoolRoutingAndObservations(t *testing.T) {
	type received struct{ key, model, path string }
	requests := make(chan received, 10)
	upstream := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Model string `json:"model"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			requests <- received{r.Header.Get("Authorization"), body.Model, r.URL.Path}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("X-Decision-Gateway-Service", "fake")
			io.WriteString(w, "data: {\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":3,\"total_tokens\":5}}\n\ndata: [DONE]\n\n")
		}))
	}
	a, b := upstream(), upstream()
	defer a.Close()
	defer b.Close()
	c := load(t, `{"mappings":[{"prefix":"/one","target_url":"`+a.URL+`","type":"api","model_aliases":[{"alias":"fast","model":"model-a"}]},{"prefix":"/two","target_url":"`+b.URL+`","type":"api","model_aliases":[{"alias":"smart","model":"model-b"}]}],"model_pools":[{"prefix":"/models","candidates":[{"service":"/one","alias":"fast"},{"service":"/two","alias":"smart"}]}]}`)
	c.Mappings[0].APIKey = "key-a"
	c.Mappings[1].APIKey = "key-b"
	var buf bytes.Buffer
	reporter := events.NewVersion(&buf, 2)
	g := relay.New(c)
	g.Observe(reporter)
	models := httptest.NewRecorder()
	g.ServeHTTP(models, httptest.NewRequest("GET", "http://gateway/models/v1/models", nil))
	if models.Code != 200 || !strings.Contains(models.Body.String(), `"auto"`) || !strings.Contains(models.Body.String(), `"smart"`) {
		t.Fatalf("model listing: %d %s", models.Code, models.Body.String())
	}
	for _, tc := range []struct{ requested, service, key, model string }{{"auto", "/one", "key-a", "model-a"}, {"smart", "/two", "key-b", "model-b"}, {"fast", "/one", "key-a", "model-a"}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "http://gateway/models/v1/chat/completions", strings.NewReader(`{"model":"`+tc.requested+`","messages":[{"content":"PRIVATE_MARKER"}],"stream":true}`))
		r.RemoteAddr = "192.0.2.10:1234"
		r.Header.Set("Authorization", "Bearer client")
		g.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "[DONE]") || w.Header().Get("X-Decision-Gateway-Service") != tc.service {
			t.Fatalf("response: %d %v %s", w.Code, w.Header(), w.Body.String())
		}
		got := <-requests
		if got.key != "Bearer "+tc.key || got.model != tc.model || got.path != "/v1/chat/completions" {
			t.Fatalf("upstream: %+v", got)
		}
	}
	reporter.Flush()
	dec := json.NewDecoder(&buf)
	var ends []events.Event
	for dec.More() {
		var event events.Event
		if err := dec.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event.Type == "request_end" && event.ModelAlias != "" {
			ends = append(ends, event)
		}
	}
	if len(ends) != 3 {
		t.Fatalf("missing events: %s", buf.String())
	}
	if ends[1].Server != c.Mappings[1].ID || ends[1].ClientIP != "192.0.2.10" || ends[1].ModelAlias != "smart" || ends[1].Model != "model-b" || !ends[1].UsageKnown || ends[1].TotalTokens != 5 {
		t.Fatalf("event: %+v", ends[1])
	}
	if strings.Contains(buf.String(), "PRIVATE_MARKER") || strings.Contains(buf.String(), "key-b") {
		t.Fatal("private request content in telemetry")
	}
	for _, tc := range []struct {
		path, body string
		status     int
	}{{"/models/v1/chat/completions", `{"model":"unknown"}`, 400}, {"/models/v1/chat/completions", strings.Repeat("x", (1<<20)+1), 413}, {"/models/custom", `{"model":"auto"}`, 404}} {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("POST", "http://gateway"+tc.path, strings.NewReader(tc.body)))
		if w.Code != tc.status {
			t.Fatalf("%s: got %d", tc.path, w.Code)
		}
	}
}

func TestModelPoolStreamingCancellationAndNoRetry(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-release:
		}
	}))
	defer func() { close(release); upstream.Close() }()
	var fallbackCalls atomic.Int64
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fallbackCalls.Add(1) }))
	defer fallback.Close()
	c := load(t, `{"mappings":[{"prefix":"/one","target_url":"`+upstream.URL+`","type":"api","model_aliases":[{"alias":"first","model":"a"}]},{"prefix":"/two","target_url":"`+fallback.URL+`","type":"api","model_aliases":[{"alias":"second","model":"b"}]}],"model_pools":[{"prefix":"/models","candidates":[{"service":"/one","alias":"first"},{"service":"/two","alias":"second"}]}]}`)
	server := httptest.NewServer(relay.New(c))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, "POST", server.URL+"/models/v1/chat/completions", strings.NewReader(`{"model":"auto","stream":true}`))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	data := make([]byte, len("data: first\n\n"))
	if _, err = io.ReadFull(response.Body, data); err != nil || string(data) != "data: first\n\n" {
		t.Fatalf("stream: %q %v", data, err)
	}
	cancel()
	response.Body.Close()
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream was not canceled")
	}
	if fallbackCalls.Load() != 0 {
		t.Fatal("request retried on fallback")
	}
}

func TestModelPoolUpstreamErrorDoesNotRetry(t *testing.T) {
	var firstCalls, fallbackCalls atomic.Int64
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstCalls.Add(1)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer first.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackCalls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer fallback.Close()
	c := load(t, `{"mappings":[{"prefix":"/one","target_url":"`+first.URL+`","type":"api","model_aliases":[{"alias":"first","model":"a"}]},{"prefix":"/two","target_url":"`+fallback.URL+`","type":"api","model_aliases":[{"alias":"second","model":"b"}]}],"model_pools":[{"prefix":"/models","candidates":[{"service":"/one","alias":"first"},{"service":"/two","alias":"second"}]}]}`)
	g := relay.New(c)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("POST", "http://gateway/models/v1/completions", strings.NewReader(`{"model":"auto"}`)))
	if w.Code != 503 || firstCalls.Load() != 1 || fallbackCalls.Load() != 0 {
		t.Fatalf("status=%d first=%d fallback=%d", w.Code, firstCalls.Load(), fallbackCalls.Load())
	}
	w = httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("POST", "http://gateway/two/v1/completions", strings.NewReader(`{"model":"second"}`)))
	if w.Code != 204 || fallbackCalls.Load() != 1 {
		t.Fatalf("direct service status=%d calls=%d", w.Code, fallbackCalls.Load())
	}
}

func TestModelPoolAutoAffinityAcrossClients(t *testing.T) {
	calls := make(chan string, 8)
	upstream := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var b struct {
				Model string `json:"model"`
			}
			json.NewDecoder(r.Body).Decode(&b)
			calls <- name + ":" + b.Model
			w.WriteHeader(204)
		}))
	}
	a, b := upstream("a"), upstream("b")
	defer a.Close()
	defer b.Close()
	c := load(t, `{"mappings":[{"prefix":"/a","target_url":"`+a.URL+`","type":"api","model_aliases":[{"alias":"fast","model":"model-a"}]},{"prefix":"/b","target_url":"`+b.URL+`","type":"api","model_aliases":[{"alias":"smart","model":"model-b"}]}],"model_pools":[{"prefix":"/models","affinity_minutes":5,"candidates":[{"service":"/a","alias":"fast"},{"service":"/b","alias":"smart"}]}]}`)
	g := relay.New(c)
	for _, tc := range []struct{ ip, model, want string }{{"192.0.2.1", "auto", "a:model-a"}, {"192.0.2.2", "auto", "b:model-b"}, {"192.0.2.1", "auto", "a:model-a"}, {"192.0.2.2", "fast", "a:model-a"}, {"192.0.2.2", "auto", "b:model-b"}} {
		req := httptest.NewRequest("POST", "http://gateway/models/v1/completions", strings.NewReader(`{"model":"`+tc.model+`"}`))
		req.RemoteAddr = tc.ip + ":1234"
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != 204 {
			t.Fatalf("%s: %d %s", tc.ip, w.Code, w.Body.String())
		}
		if got := <-calls; got != tc.want {
			t.Fatalf("got %s want %s", got, tc.want)
		}
	}
}
