# Anthropic Messages API 호환 계획

[Decision Gateway MVP 구현 계획](decision_gateway_implementation_plan.md) · [3단계 실서비스 호환 검증](implementation-03-plan.md) · [로컬 LLM 공통 접속 설계](llm-pool.md)

**상태: 부분 구현 / 실제 클라이언트 검증 대기.** 실제 클라이언트 로그에서 `POST /v1/messages?beta=true` 요청이 확인됐다. Gateway가 경로를 판별하고 기본 Anthropic Messages 요청을 OpenAI Chat Completions로 변환하는 경로를 구현했다. Responses API 전환, 4xx/405 조건부 재시도, 전체 Anthropic 필드 호환과 실제 클라이언트 검증은 남아 있다.

## 목표

Anthropic Messages API를 사용하는 클라이언트가 Gateway의 공개 경로로 요청하고, Anthropic 요청 형식을 지원하지 않는 OpenAI 호환 업스트림에서도 정상적으로 대화할 수 있도록 한다. 기본 흐름은 Anthropic Messages 요청을 OpenAI Chat Completions 요청으로 변환하고, 응답과 스트리밍 이벤트를 Anthropic 형식으로 변환하는 것이다. Anthropic 호환 업스트림을 직접 사용하는 경우에는 형식을 유지하는 중계도 검토한다.

## 구현 범위

- `POST /v1/messages` 요청을 식별하고 `model`, `messages`, `system`, 도구 호출, 생성 옵션을 검증·변환한다. 모델 별칭을 실제 업스트림 모델 이름으로 해석한다.
- 업스트림 요청에 매핑된 API 키를 적용한다. 클라이언트가 전달한 인증 값이 업스트림 키를 덮어쓰지 않게 하고, 키와 본문은 로그에 남기지 않는다.
- 비스트리밍 응답을 Anthropic Messages 응답으로 변환한다. `stream: true`에서는 SSE 이벤트를 Anthropic 형식으로 변환하며 첫 이벤트 지연, 종료 이벤트, 취소 전파를 확인한다.
- `POST /v1/messages/count_tokens`는 지원 여부와 동작을 명시적으로 정한다. 업스트림에 동등한 기능이 없을 때 정직한 오류를 반환하고, 본 요청 처리를 방해하지 않도록 클라이언트 동작을 검증한다.
- 지원하는 Anthropic 필드와 제한을 문서화한다. 미지원 필드는 조용히 버리지 않고 명확히 거부하거나 규정된 방식으로 처리한다.

## 요청에 따른 자동 처리 설계

클라이언트는 기존 Anthropic 클라이언트 설정을 유지한다. Gateway는 공개 경로 뒤의 API 경로를 확인해 `/v1/messages`는 Anthropic 방식으로, `/v1/chat/completions`와 `/v1/responses`는 OpenAI 호환 방식으로 처리한다. 경로 매핑은 업스트림 서비스 선택에 사용하고, API 경로는 프로토콜 어댑터 선택에 사용한다.

Anthropic 요청을 받으면 모델 이름과 등록된 서비스 설정을 바탕으로 업스트림 대상을 결정하고, 설정된 대상 API 능력에 맞춰 전달한다. OpenAI 호환 업스트림은 적합한 OpenAI 엔드포인트로 변환하며, Anthropic 호환 업스트림은 검증 후 원형 중계를 허용할 수 있다. 업스트림의 API 능력과 키는 기존 서비스 설정에 등록된 정보를 사용한다. API 경로만 보고 임의 업스트림 기능이나 모델을 추정하지 않는다.

LiteLLM 참고 구현도 `/v1/messages` 전용 엔드포인트에서 Anthropic 요청을 받고 공통 요청 처리기에 `anthropic_messages` 경로 유형으로 전달한다. OpenAI 계열 대상에 대한 문서상 기본 전달은 Responses API이며, Chat Completions 경로를 쓰는 설정도 제공한다. 따라서 우리 구현은 들어오는 API 형식과 업스트림의 API 형식을 별도로 다루고, 두 형식 사이에 명시적인 어댑터를 둔다.

## 완료 확인 항목

- [x] 기본 텍스트 비스트리밍 요청이 OpenAI Chat Completions 업스트림에서 응답을 받고 Anthropic 응답 형식으로 반환된다. 자동 통합 테스트에서 검증했다.
- [x] 모델 별칭, 시스템 지시, 대화 이력, 도구 호출 및 도구 결과의 기본 변환을 단위 테스트했다.
- [ ] 텍스트 SSE 이벤트 변환은 단위 테스트했다. 도구 호출 스트리밍, 종료 이벤트의 전체 호환, 클라이언트 취소의 업스트림 전파는 아직 통합 검증하지 않았다.
- [ ] 업스트림이 Chat Completions 경로를 지원하지 않을 때 Responses API 등 대체 경로로 안전하게 전환한다. 명확한 미지원 응답에만 재시도하고 결과가 불명확한 연결 실패에서는 POST를 재전송하지 않는다.
- [ ] 잘못된 인증, 잘못된 요청, 미지원 기능, 업스트림 4xx·5xx 및 연결 장애를 서로 구분해 처리한다.
- [ ] `/v1/messages/count_tokens` 지원 및 미지원 동작을 확인하고 클라이언트가 본 요청을 계속할 수 있는지 검증한다.
- [ ] API 키, 메시지 본문, 도구 인자와 응답 본문이 로그에 기록되지 않는지 확인한다.
- [ ] 실제 승인된 클라이언트에서 공개 Gateway URL을 사용한 호환 테스트를 수행하고 제품·버전, 시각, 상태 코드, 요청 ID 및 판정을 기록한다.

현재 구현은 `/v1/messages` 요청을 `/v1/chat/completions`로 변환한다. 업스트림 기본 URL이 `/v1`로 끝나면 `/chat/completions`를 붙인다. `/v1/messages/count_tokens`는 Anthropic 형식 오류로 `405`를 반환한다. 요청의 미지원 최상위 필드와 콘텐츠 블록은 업스트림으로 조용히 넘기지 않고 오류 처리한다.

허용하는 최상위 필드는 `model`, `messages`, `system`, `max_tokens`, `temperature`, `top_p`, `stop_sequences`, `stream`, `tools`, `tool_choice`, `metadata.user_id`다. 텍스트·이미지·도구 사용·도구 결과 블록을 기본 변환하며, Anthropic 전용 사고 과정·컨텍스트 관리 등 미지원 입력은 명시적으로 거부한다. 업스트림 경로 자동 전환은 아직 구현하지 않았다. 등록된 대상이 Chat Completions 경로를 지원하는지 확인한 뒤 사용해야 한다.

검증은 새 경로의 단위·가짜 업스트림 통합 테스트, `go build ./...`, `go vet ./...`가 통과했다. `go test ./...`는 기준 커밋에서도 실패하던 모델 풀 테스트 `TestModelPoolUpstreamErrorDoesNotRetry`와 `TestModelPoolAutoAffinityAcrossClients`가 503으로 실패했다. 두 실패는 Anthropic 경로 변경 전 임시 기준 복사본에서도 재현했다.

현재 확인된 LiteLLM 로그에서 `/v1/messages` 요청은 `200`으로 처리됐고, `/v1/messages/count_tokens`는 백엔드에서 `405`를 받았다. 이 기록은 실제 클라이언트가 Anthropic 경로를 사용한다는 근거이며, 자체 Gateway의 호환 완료 근거는 아니다.

## 참고 구현

- [LiteLLM Anthropic Messages 프록시 엔드포인트](https://github.com/BerriAI/litellm/blob/main/litellm/proxy/anthropic_endpoints/endpoints.py)는 `/v1/messages`와 `/v1/messages/count_tokens` 진입점을 정의한다.
- [LiteLLM OpenAI 호환 업스트림 문서](https://docs.litellm.ai/docs/providers/openai_compatible)는 Anthropic `/v1/messages` 요청을 OpenAI Responses API로 연결하는 기본 동작과 Chat Completions 경로를 선택하는 설정을 설명한다.
- [LiteLLM 문서 원본](https://github.com/BerriAI/litellm-docs/blob/main/docs/providers/openai_compatible.md)은 별도 `litellm-docs` 저장소에 있다.

LiteLLM도 무설정으로 임의 요청과 임의 업스트림을 모두 자동 호환하는 것은 아니다. 모델 목록·업스트림 API 기본 주소·키와 API 경로 연결 설정이 필요하다. 우리 Gateway에서도 자동 판별은 클라이언트 측 API 종류 설정을 없애는 의미로 한정하고, 업스트림 연결 정보와 능력 등록은 유지한다.
