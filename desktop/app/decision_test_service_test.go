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
	wantModel := "vllm-sr/Decision-2.0-Kai-0.6B"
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
	result, err := runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-2.0-Kai-0.6B", "POST", "/qwen/v1/models", services)
	if err != nil || result.Prefix != "/qwen" || len(result.ServiceID) != 64 || result.NoMatch {
		t.Fatalf("결과: %+v %v", result, err)
	}
	wantModel = "vllm-sr/Decision-2.0-Kai-0.6B"
	result, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", wantModel, "GET", "/qwen", services)
	if err != nil || result.Prefix != "/qwen" {
		t.Fatalf("Kai 결과: %+v %v", result, err)
	}
	choice = "no_match"
	wantModel = "vllm-sr/Decision-2.0-Kai-0.6B"
	result, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-2.0-Kai-0.6B", "GET", "/unknown", services)
	if err != nil || !result.NoMatch || result.ServiceID != "" {
		t.Fatalf("미일치: %+v %v", result, err)
	}
	choice = "service_2"
	if _, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-2.0-Kai-0.6B", "GET", "/qwen", services); err == nil {
		t.Fatal("비활성 또는 미등록 서비스가 허용됨")
	}
	choice = "service_1"
	result, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-2.0-Kai-0.6B", "GET", "http://192.168.1.2:8080/qwen?token=secret#section", services)
	if err != nil || result.RequestPath != "/qwen" {
		t.Fatalf("URL 경로 추출 실패: %+v %v", result, err)
	}
	if _, err = runDecisionTest(server.Client(), server.URL+"/v1/systemone", "vllm-sr/Decision-2.0-Kai-0.6B", "GET", "http://user:secret@example.com/qwen", services); err == nil {
		t.Fatal("주소 내 인증 정보가 허용됨")
	}
}

func TestRemovedModelRejected(t *testing.T) {
	for _, model := range []string{"vllm-sr/Decision-1.0-Sol-2B", "vllm-sr/vela3-lite"} {
		t.Run(model, func(t *testing.T) {
			if supportedModel(model) {
				t.Fatal("removed model must not be supported")
			}
			if _, err := runDecisionTest(nil, "", model, "GET", "/talk", nil); err == nil {
				t.Fatal("removed model must be rejected before a network request")
			}
			service := &Service{}
			if err := service.ModelActionForModel("start", model); err == nil {
				t.Fatal("removed model must not start")
			}
		})
	}
}

func TestVelaDecisionDryRun(t *testing.T) {
	for _, model := range []string{"vllm-sr/Vela-2.0-0.8B"} {
		t.Run(model, func(t *testing.T) {
			choice, responseModel := "service_1", model
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != model {
					t.Errorf("incorrect model request: %+v", body)
				}
				encoded, _ := json.Marshal(body)
				if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "192.168.") {
					t.Error("private request data leaked")
				}
				json.NewEncoder(w).Encode(map[string]any{"model": responseModel, "answers": map[string]any{"route": map[string]any{"type": "choice", "choice": choice}}})
			}))
			defer server.Close()
			candidates := []DecisionCandidate{{Prefix: "/talk", Criteria: "음성 회의 요약"}}
			request := func() (DecisionTestResult, error) {
				return runDecisionTest(server.Client(), server.URL, model, "GET", "http://192.168.1.2/회의요약?token=secret", candidates)
			}
			result, err := request()
			if err != nil || result.Prefix != "/talk" || result.RequestPath != "/회의요약" || result.Confidence != nil {
				t.Fatalf("choice: %+v %v", result, err)
			}
			responseModel = strings.TrimPrefix(model, "vllm-sr/")
			choice = "no_match"
			if result, err = request(); err != nil || !result.NoMatch {
				t.Fatalf("no match: %+v %v", result, err)
			}
			choice = "service_99"
			if _, err = request(); err == nil {
				t.Fatal("unknown choice accepted")
			}
			choice, responseModel = "service_1", "another-model"
			if _, err = request(); err == nil {
				t.Fatal("wrong model accepted")
			}
		})
	}
}
