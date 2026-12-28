# Anthropic Messages API 호환 계획

[Decision Gateway MVP 구현 계획](decision_gateway_implementation_plan.md) · [3단계 실서비스 호환 검증](implementation-03-plan.md) · [로컬 LLM 공통 접속 설계](llm-pool.md)

**상태: 미구현 / 후속 작업 대기.** 현재 LLM 중계 및 모델 별칭 변환은 OpenAI 호환 API 경로를 대상으로 한다. 실제 클라이언트 로그에서 `POST /v1/messages?beta=true` 요청이 확인되어 Anthropic Messages API 호환을 별도 구현 항목으로 기록한다. 이 계획 작성은 구현이나 호환성 검증 완료를 뜻하지 않는다.

## 목표

Anthropic Messages API를 사용하는 클라이언트가 Gateway의 공개 경로로 요청하고, Anthropic 요청 형식을 지원하지 않는 OpenAI 호환 업스트림에서도 정상적으로 대화할 수 있도록 한다. 기본 흐름은 Anthropic Messages 요청을 OpenAI Chat Completions 요청으로 변환하고, 응답과 스트리밍 이벤트를 Anthropic 형식으로 변환하는 것이다. Anthropic 호환 업스트림을 직접 사용하는 경우에는 형식을 유지하는 중계도 검토한다.

## 구현 범위

- `POST /v1/messages` 요청을 식별하고 `model`, `messages`, `system`, 도구 호출, 생성 옵션을 검증·변환한다. 모델 별칭을 실제 업스트림 모델 이름으로 해석한다.
- 업스트림 요청에 매핑된 API 키를 적용한다. 클라이언트가 전달한 인증 값이 업스트림 키를 덮어쓰지 않게 하고, 키와 본문은 로그에 남기지 않는다.
- 비스트리밍 응답을 Anthropic Messages 응답으로 변환한다. `stream: true`에서는 SSE 이벤트를 Anthropic 형식으로 변환하며 첫 이벤트 지연, 종료 이벤트, 취소 전파를 확인한다.
- `POST /v1/messages/count_tokens`는 지원 여부와 동작을 명시적으로 정한다. 업스트림에 동등한 기능이 없을 때 정직한 오류를 반환하고, 본 요청 처리를 방해하지 않도록 클라이언트 동작을 검증한다.
- 지원하는 Anthropic 필드와 제한을 문서화한다. 미지원 필드는 조용히 버리지 않고 명확히 거부하거나 규정된 방식으로 처리한다.

## 완료 확인 항목

- [ ] Anthropic 형식 비스트리밍 요청이 OpenAI 호환 업스트림에서 응답을 받고 Anthropic 응답 형식으로 반환된다.
- [ ] 모델 별칭, 시스템 지시, 대화 이력, 도구 호출 및 도구 결과를 포함한 요청 변환을 검증한다.
- [ ] 스트리밍 SSE 이벤트 순서와 종료 이벤트가 맞고, 클라이언트 취소가 업스트림 요청까지 전달된다.
- [ ] 잘못된 인증, 잘못된 요청, 미지원 기능, 업스트림 4xx·5xx 및 연결 장애를 서로 구분해 처리한다.
- [ ] `/v1/messages/count_tokens` 지원 및 미지원 동작을 확인하고 클라이언트가 본 요청을 계속할 수 있는지 검증한다.
- [ ] API 키, 메시지 본문, 도구 인자와 응답 본문이 로그에 기록되지 않는지 확인한다.
- [ ] 실제 승인된 클라이언트에서 공개 Gateway URL을 사용한 호환 테스트를 수행하고 제품·버전, 시각, 상태 코드, 요청 ID 및 판정을 기록한다.

현재 확인된 LiteLLM 로그에서 `/v1/messages` 요청은 `200`으로 처리됐고, `/v1/messages/count_tokens`는 백엔드에서 `405`를 받았다. 이 기록은 실제 클라이언트가 Anthropic 경로를 사용한다는 근거이며, 자체 Gateway의 호환 완료 근거는 아니다.
