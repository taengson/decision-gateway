# 구현 - 1 진행 현황

[작업 계획](../design/implementation-01-plan.md) · [기존 MVP 구현 계획](../design/decision_gateway_implementation_plan.md)

## 상태와 출처

- 2026-11-20 현재 작업 트리의 코드를 읽어 확인했다. Agent Manager 목록에서 `구현 - 1`을 찾지 못해 세션 원문은 미확인이다. 작업 트리 내용을 해당 세션의 결과로 단정하지 않는다.
- 코드 확인, 자동 테스트 결과, 실제 장비 인수는 별도 상태다. 이후 같은 작업 트리에서 루프백 빌드·테스트와 SSE 검증을 수행했다. 배포와 실제 장비 인수는 미수행이다.

## 기존 MVP 4단계와 현재 차이

| 기존 MVP 단계 | 현재 코드 확인 및 차이 | 근거 |
|---|---|---|
| 1. 두 망에서 중계 확인 | CLI는 `-config`, 리스너를 열지 않는 `-check`를 제공한다. 기본은 루프백이며 별도 비공개 TLS 설정으로 수신 및 원격 숫자 IP HTTPS 대상을 허용한다. 실제 두 망 연결과 반대편 직접 접속 차단은 미인수다. | [CLI](../../cmd/decision-gateway/main.go), [설정](../../internal/config/config.go) |
| 2. URL 매핑 | 엄격한 JSON 처리, 접두사 중복·포함 거부, 접두사 기반 ID·세그먼트 라우팅 및 대상 기본 경로 결합 코드가 있다. 두 `httptest` 대상에 대한 전달과 미등록 경로 미접속 등의 테스트가 통과했다. | [설정](../../internal/config/config.go), [라우팅](../../internal/routing/routing.go), [중계](../../internal/relay/relay.go), [설정 테스트](../../internal/config/config_test.go), [중계 테스트](../../internal/relay/relay_test.go) |
| 3. 실제 서비스 호환 | 웹 `Location`과 쿠키 경로를 공개 접두사로 변환하고 API 매핑의 `api_key_file`에서 읽은 키를 HTTPS 업스트림에 주입한다. 가짜 웹 로그인·후속 요청, SSE 첫 이벤트·취소 및 스트림 중단 시 POST 1회 처리를 로컬 검증했다. 실제 로그인과 실제 클라이언트·업스트림 동작은 미검증이다. | [중계](../../internal/relay/relay.go), [웹 변환](../../internal/relay/web.go), [설정](../../internal/config/config.go), [웹 테스트](../../internal/relay/web_test.go) |
| 4. 실패 처리와 인수 | 본문 크기·동시성 제한, 시간 제한, 요청 ID·상태 로그, `502`/`504` 처리 및 종료 유예 코드가 있다. 루프백 가짜 대상은 테스트 프로세스 재시작을 통해 설정 검증과 A→B→A 교체·복구를 검증했다. 실제 단절·로그 누출 및 실제 장비 인수는 확인되지 않았다. | [중계](../../internal/relay/relay.go), [CLI](../../cmd/decision-gateway/main.go), [프로세스 테스트](../../cmd/decision-gateway/main_test.go) |

기존 MVP의 1단계는 실제 두 망을 먼저 요구하지만, 승인된 실행 계획은 루프백 기준선과 보호 기능을 먼저 완성하고 비공개 조건을 확정한 후 실제 망을 인수한다. 이 문서의 다음 작업은 승인된 순서를 따른다.

API 키가 필요한 매핑은 `type: "api"`, HTTPS `target_url`, `api_key_file`을 지정한다. 상대 키 파일 경로는 설정 파일의 디렉터리를 기준으로 해석하며 파일은 일반 파일이고 그룹·기타 사용자 권한이 없어야 한다. 키는 Bearer 토큰 한 줄이며 교체 후 설정 검증과 재시작이 필요하다. `__Host-` 쿠키, 외부 SSO, 임의 HTML·JS 주소 치환은 지원하지 않는다.

## 다음 작업

1. 웹·LLM 실제 제품별 호환성과 외부 SSO 등 MVP에서 제외한 시나리오를 실제 서비스 선정 후 별도 평가한다.
2. 운영자와 방화벽, 수신·대상별 TLS 및 장비 준비를 확정한다. 원격 평문 및 DNS 대상은 지원하지 않는다.
3. 실제 두 망과 클라이언트를 인수하고 설정 교체·이전 조합 복구를 검증한다. 세부 완료 기준은 [작업 계획](../design/implementation-01-plan.md)을 따른다.

## 날짜별 확인·검증 이력

| 날짜 | 구분 | 결과 |
|---|---|---|
| 2026-11-20 | 문서·코드 확인 | 기존 MVP 계획, 승인된 실행 계획, CLI·설정·라우팅·중계와 두 테스트 파일을 읽었다. 세션 원문은 미확인이다. |
| 2026-11-20 | 최초 문서 작성 시점 | 빌드·자동 테스트는 아직 실행하지 않았다. |
| 2026-11-20 | 루프백 기준선 | 작업 트리는 `main...origin/main`, 구현 코드 등은 Git 미추적 상태였다. Go `go1.27.0 darwin/amd64`에서 `go build ./...`, `go test ./...`, `go test -race ./...`, `go vet ./...` 모두 통과했다. |
| 2026-11-20 | SSE 통합 테스트 | `internal/relay/relay_test.go`에 실제 HTTP 서버를 이용한 `TestSSEStreamingAndCancellation`을 추가했다. `POST /flash/chat/completions`가 `/v1/chat/completions`로 전달되고, 열린 SSE 응답의 첫 이벤트 수신 후 클라이언트 취소가 업스트림 컨텍스트와 핸들러 종료로 전파됨을 확인했다. 초기 테스트는 가짜 업스트림이 요청 본문을 소비하지 않아 취소 관찰에 실패했으며, 테스트 핸들러에서 본문을 소비하도록 수정한 뒤 통과했다. 프로덕션 코드는 수정하지 않았다. |
| 2026-11-20 | 독립 검증 | debug 에이전트가 소스 수정 없이 SSE 테스트 100회 반복, `go test ./...`, `go test -race ./...`, `go vet ./...` 통과를 확인했다. 이후 테스트의 서버 정리와 취소·종료 대기 시간을 보완했고, debug 에이전트가 수정 부분 검토 및 SSE 테스트 100회 재실행에 통과했다. 최종 수정 후 전체 테스트·race·vet은 재실행하지 않았다. |
| 2026-11-20 | 최종 정리 후 재검증 | 메인 작업 트리 `/Users/taeng/working/private/decision-gateway`에서 Go `go1.27.0 darwin/amd64`로 `go build ./...`, `go test ./...`, `go test -race ./...`, `go vet ./...` 모두 통과했다. 기존 SSE 테스트가 완료 기준을 충족해 코드는 수정하지 않았다. 독립 debug 검증에서도 `go test ./internal/relay -run '^TestSSEStreamingAndCancellation$' -count=100`과 전체 테스트·race·vet이 통과했다. 구현 코드 등은 여전히 Git 미추적 상태였다. |
| 2026-11-20 | 1-3·1-4 코드 및 루프백 검증 | 원본 작업 트리에서 명시적 비공개 HTTPS 설정, 인증서·CIDR·Host 검증, 원격 숫자 IP HTTPS 제한, 신뢰 전달 헤더와 10초 유예 종료를 추가했다. 설정 거부·헤더·접근 통제, 테스트 전용 신뢰 루트를 주입한 업스트림 TLS 성공과 미신뢰 TLS 거부, 진행 중 요청의 유예 종료 및 가짜 대상 A→B→A 핸들러 교체를 테스트했다. Go `go1.27.0 darwin/amd64`에서 `go build ./...`, `go test ./...`, `go test -race ./...`, `go vet ./...` 통과. 실제 장비와 프로세스 재시작·유예 초과 강제 종료는 미검증이다. |
| 2026-11-20 | 추가 종료·재시작 검증 | 테스트용 단축 유예 시간으로 초과 시 연결이 강제로 닫히는지 확인했다. 테스트 실행파일의 별도 프로세스에서 실제 `main`과 SIGTERM을 사용해 루프백 가짜 업스트림 A→잘못된 설정의 `-check` 거부→B→A 순서를 검증했다. 최종 코드에서 `go build ./...`, `go test ./...`, `go test -race ./...`, `go vet ./...` 통과. 실제 TLS 리스너·장비에 대한 재시작 인수를 뜻하지 않는다. |
| 2026-11-20 | 1-2 웹·LLM 로컬 구현 | 웹 리다이렉트와 쿠키 경로 변환, HTTPS API 키 파일 참조·주입을 구현했다. 가짜 웹 로그인·쿠키·후속 요청, TLS 키 주입, 잘못된 설정과 리다이렉트, 스트림 중단 후 POST 1회를 테스트했다. 원본 작업 트리에서 `go build ./...`, `go test ./...`, `go test -race ./...`, `go vet ./...` 통과. `__Host-` 쿠키 및 외부 SSO는 지원하지 않는다. |
| 2026-11-20 | 실제 환경 | 배포 및 실제 두 망·실제 장비 인수와 현장 설정 교체·복구는 미수행이다. |
