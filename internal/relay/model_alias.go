package relay

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"decision-gateway/internal/config"
)

// rewriteModelAlias applies only to supported OpenAI-compatible JSON calls.
func rewriteModelAlias(r *http.Request, prefix string, aliases []config.ModelAlias) (string, error) {
	if len(aliases) == 0 || !modelRequest(r, prefix) {
		return "", nil
	}
	if encoding := r.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return "", errors.New("encoded requests are not supported for model aliases")
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return "", err
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(data, &body) != nil || body == nil {
		return "", errors.New("invalid JSON request")
	}
	var requested string
	if json.Unmarshal(body["model"], &requested) != nil || requested == "" {
		return "", errors.New("model alias is required")
	}
	for _, alias := range aliases {
		if alias.Alias == requested {
			body["model"], _ = json.Marshal(alias.Model)
			data, err = json.Marshal(body)
			if err != nil {
				return "", err
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			r.ContentLength = int64(len(data))
			r.TransferEncoding = nil
			return requested, nil
		}
	}
	return "", errors.New("unknown model alias")
}

func modelRequest(r *http.Request, prefix string) bool {
	if r.Method != http.MethodPost {
		return false
	}
	path := strings.TrimPrefix(r.URL.Path, prefix)
	switch path {
	case "/v1/chat/completions", "/v1/completions", "/v1/responses", "/v1/embeddings", "/chat/completions", "/completions", "/responses", "/embeddings", "/v1/messages", "/messages":
		return true
	default:
		return false
	}
}
