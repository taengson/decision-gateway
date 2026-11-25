package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"decision-gateway/internal/config"
)

type DecisionCandidate struct {
	Prefix   string `json:"prefix"`
	Criteria string `json:"criteria"`
	Active   *bool  `json:"active,omitempty"`
}
type DecisionTestResult struct {
	Prefix      string   `json:"prefix"`
	ServiceID   string   `json:"service_id"`
	NoMatch     bool     `json:"no_match"`
	Confidence  *float64 `json:"confidence,omitempty"`
	DurationMS  int64    `json:"duration_ms"`
	RequestPath string   `json:"request_path"`
}

// DecisionTest is an isolated dry run: it never routes the request or receives target URLs or API keys.
func (s *Service) DecisionTest(model, method, path string, candidates []DecisionCandidate) (DecisionTestResult, error) {
	client := &http.Client{Timeout: 120 * time.Second, Transport: &http.Transport{Proxy: nil}}
	return runDecisionTest(client, "http://127.0.0.1:8899/v1/systemone", model, method, path, candidates)
}

func runDecisionTest(client *http.Client, endpoint, model, method, path string, candidates []DecisionCandidate) (DecisionTestResult, error) {
	if !supportedModel(model) {
		return DecisionTestResult{}, errors.New("지원하지 않는 모델입니다")
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	path = strings.TrimSpace(path)
	if method != "GET" && method != "POST" && method != "PUT" && method != "PATCH" && method != "DELETE" {
		return DecisionTestResult{}, errors.New("요청 메서드를 선택하세요")
	}
	if len(path) > 4096 {
		return DecisionTestResult{}, errors.New("입력 주소가 너무 깁니다")
	}
	u, err := url.Parse(path)
	if err != nil || u.User != nil || u.Opaque != "" || (u.IsAbs() && ((u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "")) || (!u.IsAbs() && u.Host != "") {
		return DecisionTestResult{}, errors.New("HTTP 주소 또는 /로 시작하는 경로를 입력하세요")
	}
	escaped := u.EscapedPath()
	if escaped == "" && u.IsAbs() {
		escaped = "/"
	}
	if len(escaped) > 2048 || config.ValidatePath(escaped) != nil {
		return DecisionTestResult{}, errors.New("올바른 요청 경로를 입력하세요")
	}
	path, err = url.PathUnescape(escaped)
	if err != nil {
		return DecisionTestResult{}, errors.New("올바른 요청 경로를 입력하세요")
	}
	criteria := map[string]string{"no_match": "어느 서비스에도 해당하지 않는 요청"}
	choices := map[string]string{}
	seen := map[string]bool{}
	for _, c := range candidates {
		if c.Active != nil && !*c.Active {
			continue
		}
		if c.Prefix == "" || len(c.Prefix) > 512 || c.Prefix == "/" || strings.HasSuffix(c.Prefix, "/") || strings.ContainsAny(c.Prefix, "%?#") || config.ValidatePath(c.Prefix) != nil || seen[c.Prefix] {
			return DecisionTestResult{}, errors.New("활성 서비스의 공개 경로가 비어 있거나 올바르지 않습니다")
		}
		seen[c.Prefix] = true
		description := strings.TrimSpace(c.Criteria)
		if description == "" || len(description) > 2048 {
			return DecisionTestResult{}, fmt.Errorf("%s의 선택 기준을 입력하세요 (최대 2048바이트)", c.Prefix)
		}
		if len(choices) >= 254 {
			return DecisionTestResult{}, errors.New("활성 서비스는 최대 254개까지 테스트할 수 있습니다")
		}
		key := fmt.Sprintf("service_%d", len(choices)+1)
		choices[key] = c.Prefix
		criteria[key] = fmt.Sprintf("공개 경로: %s. 선택 기준: %s", c.Prefix, description)
	}
	if len(choices) == 0 {
		return DecisionTestResult{}, errors.New("선택 기준이 있는 활성 서비스를 하나 이상 등록하세요")
	}
	body, err := json.Marshal(map[string]any{"model": model, "state": map[string]string{"method": method, "path": path}, "questions": map[string]any{"route": map[string]any{"type": "choice", "instructions": "요청에 대응하는 서비스를 선택하세요. 일치하는 서비스가 없으면 no_match를 선택하세요.", "criteria": criteria}}})
	if err != nil {
		return DecisionTestResult{}, errors.New("테스트 요청을 만들 수 없습니다")
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return DecisionTestResult{}, errors.New("모델 요청을 만들 수 없습니다")
	}
	req.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return DecisionTestResult{}, errors.New("로컬 모델에 연결하지 못했습니다. 모델 준비 및 실행 상태를 확인하세요")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound {
			return DecisionTestResult{}, errors.New("선택한 모델을 찾지 못했습니다. 모델을 선택한 뒤 준비 및 실행하세요")
		}
		return DecisionTestResult{}, fmt.Errorf("모델 요청 실패 (HTTP %d). 실행 내용과 모델 상태를 확인하세요", resp.StatusCode)
	}
	var payload struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Type       string   `json:"type"`
			Choice     string   `json:"choice"`
			Confidence *float64 `json:"confidence"`
		} `json:"answers"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload) != nil {
		return DecisionTestResult{}, errors.New("모델 응답을 읽을 수 없습니다")
	}
	if payload.Model != "" && payload.Model != model && payload.Model != strings.TrimPrefix(model, "vllm-sr/") {
		return DecisionTestResult{}, errors.New("실행 중인 모델이 선택한 모델과 다릅니다. 모델 종료 후 다시 실행하세요")
	}
	answer, ok := payload.Answers["route"]
	if !ok || answer.Type != "choice" {
		return DecisionTestResult{}, errors.New("모델이 올바른 선택 결과를 반환하지 않았습니다")
	}
	result := DecisionTestResult{DurationMS: time.Since(start).Milliseconds(), Confidence: answer.Confidence, RequestPath: path}
	if answer.Choice == "no_match" {
		result.NoMatch = true
		return result, nil
	}
	prefix, ok := choices[answer.Choice]
	if !ok {
		return DecisionTestResult{}, errors.New("모델이 등록되지 않은 서비스 ID를 반환했습니다")
	}
	sum := sha256.Sum256([]byte(prefix))
	result.Prefix = prefix
	result.ServiceID = hex.EncodeToString(sum[:])
	return result, nil
}
