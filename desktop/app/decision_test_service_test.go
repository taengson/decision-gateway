package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecisionDryRun(t *testing.T) {
	choice := "service_1"
	wantModel := "vllm-sr/Decision-1.0-Sol-2B"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.URL.Path != "/v1/systemone" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("모델 요청 형식 오류")
		}
		encoded, _ := json.Marshal(body)
		if body["model"] != wantModel {
			t.Errorf("모델: %v, 기대: %s", body["model"], wantModel)
		}
		if strings.Contains(string(encoded), "192.168.") || strings.Contains(string(encoded), "secret") {
			t.Error("비밀 정보 유출")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{"route": map[string]any{"type": "choice", "choice": choice, "confidence": 0.9}}})
	}))
	defer server.Close()
	inactive := false
	services := []DecisionCandidate{{Prefix: "/qwen", Criteria: "/qwen 경로"}, {Prefix: "/off", Criteria: "secret", Active: &inactive}}
	result, err := runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-1.0-Sol-2B", "POST", "/qwen/v1/models", services)
	if err != nil || result.Prefix != "/qwen" || len(result.ServiceID) != 64 || result.NoMatch {
		t.Fatalf("결과: %+v %v", result, err)
	}
	wantModel = "vllm-sr/Decision-2.0-Kai-0.6B"
	result, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", wantModel, "GET", "/qwen", services)
	if err != nil || result.Prefix != "/qwen" {
		t.Fatalf("Kai 결과: %+v %v", result, err)
	}
	choice = "no_match"
	wantModel = "vllm-sr/Decision-1.0-Sol-2B"
	result, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-1.0-Sol-2B", "GET", "/unknown", services)
	if err != nil || !result.NoMatch || result.ServiceID != "" {
		t.Fatalf("미일치: %+v %v", result, err)
	}
	choice = "service_2"
	if _, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-1.0-Sol-2B", "GET", "/qwen", services); err == nil {
		t.Fatal("비활성 또는 미등록 서비스가 허용됨")
	}
	choice = "service_1"
	result, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-1.0-Sol-2B", "GET", "http://192.168.1.2:8080/qwen?token=secret#section", services)
	if err != nil || result.RequestPath != "/qwen" {
		t.Fatalf("URL 경로 추출 실패: %+v %v", result, err)
	}
	if _, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-1.0-Sol-2B", "GET", "http://user:secret@example.com/qwen", services); err == nil {
		t.Fatal("주소 내 인증 정보가 허용됨")
	}
}
