package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"decision-gateway/internal/config"
)

func TestDiscoveryAndExistingRouting(t *testing.T) {
	for _, model := range []string{config.DefaultDecisionModel, "vllm-sr/Decision-2.0-Kai-0.6B"} {
		t.Run(model, func(t *testing.T) { testDiscoveryAndExistingRouting(t, model) })
	}
}

func testDiscoveryAndExistingRouting(t *testing.T, selectedModel string) {
	var modelCalls atomic.Int32
	var choice atomic.Value
	choice.Store("service_1")
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelCalls.Add(1)
		body, _ := io.ReadAll(r.Body)
		var request struct {
			Model string `json:"model"`
		}
		if json.Unmarshal(body, &request) != nil || request.Model != selectedModel {
			t.Errorf("wrong decision model: %s", body)
		}
		if strings.Contains(string(body), "secret") || strings.Contains(string(body), "127.0.0.1") || strings.Contains(string(body), "queryvalue") {
			t.Error("private data sent to model")
		}
		json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{"route": map[string]string{"type": "choice", "choice": choice.Load().(string)}}})
	}))
	defer model.Close()
	old := decisionEndpoint
	decisionEndpoint = model.URL
	defer func() { decisionEndpoint = old }()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "upstream") }))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	cfg := &config.Config{Decision: &config.Decision{Enabled: true, Model: selectedModel, TimeoutSeconds: 2}, Mappings: []config.Mapping{{Prefix: "/talk", ID: "talk-id", Type: "web", Target: u, Criteria: "음성 전사"}, {Prefix: "/api", ID: "api-id", Type: "api", Target: u, Criteria: "모델 API"}}}
	g := New(cfg)
	call := func(path, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "http://gateway"+path, nil)
		req.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		return w
	}
	w := call("/talk/hello", "text/html")
	if w.Code != 200 || modelCalls.Load() != 0 {
		t.Fatalf("registered request: %d calls %d", w.Code, modelCalls.Load())
	}
	w = call("/unknown?token=queryvalue", "text/html")
	if w.Code != 303 || w.Header().Get("Location") != "/talk" {
		t.Fatalf("decision redirect: %d %s", w.Code, w.Header().Get("Location"))
	}
	w = call("/unknown", "application/json")
	if w.Code != 404 || modelCalls.Load() != 1 {
		t.Fatalf("api request: %d calls %d", w.Code, modelCalls.Load())
	}
	choice.Store("no_match")
	w = call("/other", "text/html")
	if w.Code != 404 || !strings.Contains(w.Body.String(), "서비스를 찾지 못했습니다") {
		t.Fatalf("no match: %d %s", w.Code, w.Body.String())
	}
	choice.Store("service_99")
	w = call("/other", "text/html")
	if w.Code != 503 || !strings.Contains(w.Body.String(), "사용할 수 없습니다") {
		t.Fatalf("invalid choice: %d", w.Code)
	}
	choice.Store("service_2")
	w = call("/api-keyword", "text/html")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "/api") || w.Header().Get("Location") != "" {
		t.Fatalf("api result: %d", w.Code)
	}
	w = call("/__gateway/find?path=%2Ftalk%2Fx", "text/html")
	if w.Code != 303 || w.Header().Get("Location") != "/talk/x" {
		t.Fatalf("manual input: %d %s", w.Code, w.Header().Get("Location"))
	}
	w = call("/__gateway/find?path=%2F%2Fevil.example", "text/html")
	if w.Code != 400 {
		t.Fatalf("invalid input: %d", w.Code)
	}
	before := modelCalls.Load()
	cfg.Mappings[0].WebRoot = true
	g = New(cfg)
	w = call("/assets/app.js", "*/*")
	if w.Code != 200 || modelCalls.Load() != before {
		t.Fatalf("webroot fallback: %d", w.Code)
	}
	// Direct browser address-bar input may invoke discovery even with a web root.
	choice.Store("service_1")
	request := httptest.NewRequest("GET", "http://gateway/voice", nil)
	request.Header.Set("Accept", "text/html")
	request.Header.Set("Sec-Fetch-Dest", "document")
	request.Header.Set("Sec-Fetch-Mode", "navigate")
	request.Header.Set("Sec-Fetch-Site", "none")
	request.Header.Set("Sec-Fetch-User", "?1")
	w = httptest.NewRecorder()
	g.ServeHTTP(w, request)
	if w.Code != 303 || w.Header().Get("Location") != "/talk" || modelCalls.Load() != before+1 {
		t.Fatalf("direct browser discovery: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Browsers that omit fetch metadata still get discovery for address input.
	noMetadata := httptest.NewRequest("GET", "http://gateway/voice", nil)
	noMetadata.Header.Set("Accept", "text/html")
	w = httptest.NewRecorder()
	g.ServeHTTP(w, noMetadata)
	if w.Code != 303 || w.Header().Get("Location") != "/talk" || modelCalls.Load() != before+2 {
		t.Fatalf("headerless navigation: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Same-origin web navigation still belongs to the root web application.
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	w = httptest.NewRecorder()
	g.ServeHTTP(w, request)
	if w.Code != 200 || modelCalls.Load() != before+2 {
		t.Fatalf("same-origin fallback: %d", w.Code)
	}
	choice.Store("service_2")
	w = call("/__gateway/find?path=%2Fvoice", "text/html")
	if w.Code != 200 || modelCalls.Load() != before+3 {
		t.Fatalf("explicit discovery: %d", w.Code)
	}
}

func TestDiscoveryModelFailureDoesNotBreakRegisteredService(t *testing.T) {
	old := decisionEndpoint
	decisionEndpoint = "http://127.0.0.1:1/v1/systemone"
	defer func() { decisionEndpoint = old }()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	g := New(&config.Config{Decision: &config.Decision{Enabled: true, Model: "vllm-sr/Decision-2.0-Kai-0.6B", TimeoutSeconds: 1}, Mappings: []config.Mapping{{Prefix: "/web", ID: "web", Type: "web", Target: u, Criteria: "웹"}}})
	req := httptest.NewRequest("GET", "http://gateway/unknown", nil)
	req.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "모델의 실행 상태") {
		t.Fatalf("model failure %d %s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest("GET", "http://gateway/web/ok", nil)
	w = httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 200 || w.Body.String() != "ok" {
		t.Fatalf("normal routing %d %s", w.Code, w.Body.String())
	}
}
