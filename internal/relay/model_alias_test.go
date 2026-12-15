package relay

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"decision-gateway/internal/config"
)

func TestRewriteModelAlias(t *testing.T) {
	aliases := []config.ModelAlias{{Alias: "fast", Model: "qwen:7b"}}
	r := httptest.NewRequest("POST", "/llm/v1/chat/completions", strings.NewReader(`{"model":"fast","messages":[{"role":"user","content":"hello"}],"stream":true}`))
	alias, err := rewriteModelAlias(r, "/llm", aliases)
	if err != nil || alias != "fast" {
		t.Fatalf("alias=%q err=%v", alias, err)
	}
	b, _ := io.ReadAll(r.Body)
	var body map[string]any
	if json.Unmarshal(b, &body) != nil || body["model"] != "qwen:7b" || body["stream"] != true || r.ContentLength != int64(len(b)) {
		t.Fatalf("unexpected body: %s", b)
	}
	r = httptest.NewRequest("POST", "/llm/v1/chat/completions", strings.NewReader(`{"model":"missing"}`))
	if _, err := rewriteModelAlias(r, "/llm", aliases); err == nil {
		t.Fatal("unknown alias accepted")
	}
	r = httptest.NewRequest("POST", "/llm/custom", strings.NewReader(`{"model":"missing"}`))
	if _, err := rewriteModelAlias(r, "/llm", aliases); err != nil {
		t.Fatal(err)
	}
}
