package decision

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"decision-gateway/internal/config"
)

var ErrNoMatch = errors.New("no matching service")
var ErrInvalid = errors.New("invalid decision response")

// Select sends only public paths and criteria to a local decision model.
func Select(ctx context.Context, endpoint, model, path string, mappings []config.Mapping) (string, error) {
	choices := map[string]string{}
	criteria := map[string]string{"no_match": "어느 서비스에도 해당하지 않는 요청"}
	for _, m := range mappings {
		if m.Active != nil && !*m.Active {
			continue
		}
		if strings.TrimSpace(m.Criteria) == "" {
			continue
		}
		if len(choices) >= 254 || len(m.Criteria) > 2048 {
			return "", ErrInvalid
		}
		key := fmt.Sprintf("service_%d", len(choices)+1)
		choices[key] = m.ID
		criteria[key] = fmt.Sprintf("공개 경로: %s. 선택 기준: %s", m.Prefix, strings.TrimSpace(m.Criteria))
	}
	if len(choices) == 0 {
		return "", ErrNoMatch
	}
	payload := map[string]any{"model": model, "state": map[string]string{"method": "GET", "path": path}, "questions": map[string]any{"route": map[string]any{"type": "choice", "instructions": "요청에 대응하는 서비스를 선택하세요. 일치하는 서비스가 없으면 no_match를 선택하세요.", "criteria": criteria}}}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 120 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", errors.New("decision service unavailable")
	}
	var result struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Type   string `json:"type"`
			Choice string `json:"choice"`
		} `json:"answers"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result) != nil {
		return "", ErrInvalid
	}
	if result.Model != "" && result.Model != model && result.Model != strings.TrimPrefix(model, "vllm-sr/") {
		return "", ErrInvalid
	}
	answer, ok := result.Answers["route"]
	if !ok || answer.Type != "choice" {
		return "", ErrInvalid
	}
	if answer.Choice == "no_match" {
		return "", ErrNoMatch
	}
	id, ok := choices[answer.Choice]
	if !ok || id == "" {
		return "", ErrInvalid
	}
	return id, nil
}
