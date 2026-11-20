# Decision Gateway

Decision Gateway는 하나의 HTTPS 주소로 웹 서비스와 OpenAI 호환 로컬 LLM API에 접근할 수 있도록 설계 중인 HTTP 게이트웨이입니다. 클라이언트는 업스트림의 주소, 포트, API 키를 알 필요 없이 Gateway를 통해 요청을 보냅니다.

현재는 설계 초안 단계이며, 실행 가능한 구현은 아직 없습니다.

## 요청 처리 방식

1. Gateway가 호출자를 인증하고, 서비스별 호스트명이나 경로에 이미 연결된 서비스가 있는지 확인합니다.
2. 새 요청의 목적지가 불명확하면, Decision 엔진이 HTTP 메서드, 경로, 모델 ID 등 허용된 요청 특성을 바탕으로 등록 후보 중 `service_id`를 선택합니다.
3. Gateway가 서비스 등록 여부와 호출자 권한을 검증한 뒤, 보호된 저장소에서 연결 정보를 조회해 요청과 응답을 중계합니다.

웹 로그인 이후의 요청은 동일한 서비스에 연결합니다. 서비스 선택이 모호하거나 권한 확인에 실패하면 연결을 차단합니다.

## 구현 계획

- Go 단일 바이너리에서 `httputil.ReverseProxy`를 사용해 기본 HTTP 중계를 구현합니다.
- 요청 특성 추출과 Decision 인터페이스를 연결하고, 서비스별 접근 정책과 암호화된 연결 정보 저장소를 추가합니다.
- 일반 웹 서비스 한 개와 OpenAI 호환 LLM 서버 한 개를 대상으로 로그인, 정적 파일, JSON 응답, SSE 스트리밍 및 취소를 검증합니다. 파일 전송과 WebSocket 호환성도 검증할 계획입니다.

## 설계 문서

`docs/design/`에서 v0.1 설계 초안을 관리합니다. 아키텍처, 위협 모델, 단계별 구현 계획과 인수 기준은 설계서에서 확인할 수 있습니다.

- [Markdown 설계서](docs/design/decision_gateway_design.md)
- [Word 설계서](docs/design/decision_gateway_design.docx)
