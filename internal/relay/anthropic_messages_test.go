package relay

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"decision-gateway/internal/config"
)

func TestGatewayTranslatesAnthropicMessages(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	upstream := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer upstream-key" || r.Header.Get("x-api-key") != "" {
			http.Error(w, "unexpected upstream request", http.StatusBadRequest)
			return
		}
		var body struct {
			Model    string          `json:"model"`
			Messages []openAIMessage `json:"messages"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "real-model" || len(body.Messages) != 1 {
			data, _ := json.Marshal(body)
			http.Error(w, fmt.Sprintf("unexpected translated body %s", data), http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"id":"chatcmpl-test","model":"real-model","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"hello back"}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
	})}
	go func() { _ = upstream.Serve(listener) }()
	defer func() { _ = upstream.Close() }()

	target, err := url.Parse("http://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	gateway := New(&config.Config{Listen: "127.0.0.1:4040", Mappings: []config.Mapping{{Prefix: "/llm", ID: "llm", Type: "api", Target: target, APIKey: "upstream-key", ModelAliases: []config.ModelAlias{{Alias: "fast", Model: "real-model"}}}}})
	req := httptest.NewRequest(http.MethodPost, "/llm/v1/messages?beta=true", strings.NewReader(`{"model":"fast","max_tokens":32,"messages":[{"role":"user","content":"hello"}]}`))
	req.Header.Set("x-api-key", "client-key")
	req.Header.Set("anthropic-version", "2023-06-01")
	result := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { gateway.ServeHTTP(result, req); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Gateway request timed out")
	}
	if result.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", result.Code, result.Body.String())
	}
	var response struct {
		Type    string `json:"type"`
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage map[string]int `json:"usage"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Type != "message" || response.Model != "real-model" || len(response.Content) != 1 || response.Content[0].Text != "hello back" || response.Usage["input_tokens"] != 3 {
		t.Fatalf("unexpected Anthropic response: %s", result.Body.String())
	}
	countRequest := httptest.NewRequest(http.MethodPost, "/llm/v1/messages/count_tokens", strings.NewReader(`{"model":"fast","messages":[{"role":"user","content":"hello"}]}`))
	countResult := httptest.NewRecorder()
	gateway.ServeHTTP(countResult, countRequest)
	if countResult.Code != http.StatusMethodNotAllowed || !strings.Contains(countResult.Body.String(), `"type":"error"`) {
		t.Fatalf("count_tokens status=%d body=%s", countResult.Code, countResult.Body.String())
	}
}

func TestClassifyAPIProtocol(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         apiProtocol
	}{
		{http.MethodPost, "/llm/v1/messages", apiProtocolAnthropicMessages},
		{http.MethodPost, "/llm/v1/messages/count_tokens", apiProtocolAnthropicCountTokens},
		{http.MethodPost, "/llm/v1/chat/completions", apiProtocolOpenAI},
		{http.MethodPost, "/llm/v1/responses", apiProtocolOpenAI},
		{http.MethodGet, "/llm/v1/messages", apiProtocolUnknown},
		{http.MethodPost, "/llm/v1/messages/other", apiProtocolUnknown},
	} {
		if got := classifyAPIProtocol(tc.method, tc.path, "/llm"); got != tc.want {
			t.Errorf("classifyAPIProtocol(%q, %q)=%v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestAnthropicToOpenAIRequest(t *testing.T) {
	input := `{"model":"fast","max_tokens":96,"stream":true,"system":"Be concise","messages":[{"role":"user","content":"hello"},{"role":"assistant","content":[{"type":"tool_use","id":"call-1","name":"lookup","input":{"q":"x"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call-1","content":"found"}]}],"tools":[{"name":"lookup","description":"Find a value","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}],"tool_choice":{"type":"auto"}}`
	got, alias, model, stream, err := anthropicToOpenAIRequest([]byte(input), []config.ModelAlias{{Alias: "fast", Model: "model-a"}})
	if err != nil {
		t.Fatal(err)
	}
	if alias != "fast" || model != "model-a" || !stream {
		t.Fatalf("alias=%q model=%q stream=%v", alias, model, stream)
	}
	var body struct {
		Model      string          `json:"model"`
		Messages   []openAIMessage `json:"messages"`
		MaxTokens  int             `json:"max_tokens"`
		ToolChoice string          `json:"tool_choice"`
	}
	if err := json.Unmarshal(got, &body); err != nil {
		t.Fatal(err)
	}
	if body.Model != "model-a" || body.MaxTokens != 96 || body.ToolChoice != "auto" || len(body.Messages) != 4 {
		t.Fatalf("unexpected translated request: %s", got)
	}
	if len(body.Messages[2].ToolCalls) != 1 || body.Messages[2].ToolCalls[0].Function.Name != "lookup" || body.Messages[3].Role != "tool" {
		t.Fatalf("tool history was not translated: %#v", body.Messages)
	}
}

func TestAnthropicToOpenAIRequestRejectsUnknownAlias(t *testing.T) {
	_, _, _, _, err := anthropicToOpenAIRequest([]byte(`{"model":"other","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`), []config.ModelAlias{{Alias: "fast", Model: "model-a"}})
	if err == nil {
		t.Fatal("unknown model alias accepted")
	}
}

func TestAnthropicToOpenAIRequestRejectsUnsupportedParameter(t *testing.T) {
	_, _, _, _, err := anthropicToOpenAIRequest([]byte(`{"model":"m","max_tokens":1,"messages":[{"role":"user","content":"hi"}],"context_management":{}}`), nil)
	if err == nil || !strings.Contains(err.Error(), "unsupported Anthropic parameter") {
		t.Fatalf("unsupported parameter error=%v", err)
	}
}

func TestAnthropicToOpenAIRequestRejectsUnsupportedContentBlock(t *testing.T) {
	_, _, _, _, err := anthropicToOpenAIRequest([]byte(`{"model":"m","max_tokens":1,"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"private"}]}]}`), nil)
	if err == nil || !strings.Contains(err.Error(), "unsupported Anthropic content block") {
		t.Fatalf("unsupported content block error=%v", err)
	}
}

func TestOpenAIToAnthropicResponse(t *testing.T) {
	input := `{"id":"chatcmpl-1","model":"model-a","choices":[{"finish_reason":"tool_calls","message":{"content":"checking","tool_calls":[{"id":"call-1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"x\"}"}}]}}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`
	got, err := openAIToAnthropicResponse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Type    string         `json:"type"`
		Stop    string         `json:"stop_reason"`
		Usage   map[string]int `json:"usage"`
		Content []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"content"`
	}
	if err := json.Unmarshal(got, &body); err != nil {
		t.Fatal(err)
	}
	if body.Type != "message" || body.Stop != "tool_use" || body.Usage["input_tokens"] != 7 || len(body.Content) != 2 || body.Content[1].Name != "lookup" {
		t.Fatalf("unexpected Anthropic response: %s", got)
	}
}

func TestAnthropicSSEBody(t *testing.T) {
	source := io.NopCloser(strings.NewReader("data: {\"id\":\"x\",\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":null}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	got, err := io.ReadAll(anthropicSSEBody(source, "m"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"event: message_start", "event: content_block_start", "event: content_block_delta", "hello", "event: message_delta", "event: message_stop"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("Anthropic SSE output missing %q: %s", want, got)
		}
	}
}
