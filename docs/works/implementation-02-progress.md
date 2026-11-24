# 구현 - 2 진행 현황 및 실행 기록

[구현 - 2 작업 계획](../design/implementation-02-plan.md) · [구현 - 1 진행 기록](implementation-01-progress.md) · [기존 MVP 구현 계획](../design/decision_gateway_implementation_plan.md)

## 현재 상태

**2-1 세 OS 배포 자산 추가 / 2-2 운영 절차 보완 / 2-3 로컬 검증 진행 / 현장 인수 미수행.**

`구현 - 2`는 비공개 Linux 배포 준비와 로컬 운영 검증을 위한 별도 작업 묶음이며, 기존 MVP 2단계 URL 매핑을 다시 구현하는 단계가 아니다. 1단계에서 보고한 빌드·테스트 결과는 [구현 - 1 진행 기록](implementation-01-progress.md)의 기준선이며 2단계의 검증 통과를 의미하지 않는다.

| 작업 | 상태 | 완료 기준 및 확인할 근거 |
|---|---|---|
| 2-1. 세 OS 배포 자산 | 구현 및 검증 진행 | 설치·빌드·실행 스크립트와 가상 설정 예시를 추가했다. 플랫폼별 실행 검증은 아래 기록을 참조한다. |
| 2-2. 운영·복구 절차 | 문서화 | README에 `-check`, 기동 확인, 설정 교체·재시작 및 실패 시 이전 조합 복구 절차를 설명한다. |
| 2-3. 로컬 운영 검증 | 진행 중 | 가짜 서버·테스트 인증서로 CLI HTTPS, 허용·거부, 설정 교체·복구 및 전체 회귀 명령을 확인한다. |
| 별도 실제 환경 인수 | 미수행 | 운영자가 승인한 Linux 장비·두 망·클라이언트·방화벽·TLS 환경에서 별도로 확인한다. |

## 실행 기록

새 작업이 끝날 때마다 작업 트리와 버전, 변경 파일, 정확한 검증 명령·결과, 이슈와 다음 작업을 추가한다. 비밀값과 실제 내부 주소는 기록하지 않는다. 실패·미실행도 그대로 기록하며 코드 구현, 로컬 검증, 현장 인수를 구분한다.

### 데스크톱 관리 앱 작업 (부분 완료)

별도 [데스크톱 앱 계획](../design/desktop-management-plan.md)과 [진행 기록](desktop-management-progress.md)에서 후속 상태를 관리한다. 아래는 당시 실행 이력이다.

원본 `main`의 기존 미커밋 변경 위에서 CLI 관리 이벤트·부모 종료 감지, `desktop/` 관리 계층과 Wails 화면, `scripts/desktop/` 빌드·실행 경로를 추가했다. macOS darwin/amd64, Go 1.27.0에서 CLI `go build ./...`, `go test ./... -count=1`, `go test -race ./... -count=1`, `go vet ./...` 통과. `desktop/`과 `desktop/app/`에서도 Go 테스트·race·vet 통과, 프런트엔드 `npm ci`, `npm run build`, `npm audit` 통과(취약점 0건). macOS 번들은 최초 빌드했으나 이후 소스·프런트엔드가 변경돼 최종 번들의 재빌드가 필요하다. 링크 시 macOS 최소 버전 불일치 경고가 발생했다.

**미완료:** macOS·Ubuntu 26.04 실제 GUI 조작·인수, WebView 외부 탐색 차단, 실행 중/저장 설정 비교 표시, 일부 복구·오류 시나리오와 UI 자동화. `orca` UI 검증 도구와 Ubuntu GUI 환경이 없어 실제 화면은 검증하지 못했다. 따라서 GUI는 개발 중이며 운영 준비 완료가 아니다. 기존 HTTPS 업스트림/API 키 및 두 네트워크 현장 인수 공백도 그대로다.

| 날짜 | 작업 트리 / 버전 | 변경 파일 | 검증 명령 및 결과 | 이슈 / 다음 작업 |
|---|---|---|---|---|
| 2026-11-20 | 원본 저장소; 기존 작업 트리에는 미추적 파일이 있음 | `docs/works/implementation-02-plan.md`, `docs/works/implementation-02-progress.md` | 문서 작성 및 기존 계획·설정 확인. 빌드·테스트·배포 미실행. | 2-1부터 별도 실행 시 기록을 갱신한다. |
| 2026-11-23 | 원본 저장소 `main`, `2cabc88` 기반 미커밋 변경 | `.gitignore`, `scripts/`, `examples/`, `README.md`, 이 계획·진행 문서 | macOS amd64에서 설치 확인(패키지 변경 없음), 빌드, 예시 `--check`, 리스너 전경 기동·종료 성공. Go 없는 PATH와 다른 작업 디렉터리에서 사전 빌드 바이너리 `--check`, 누락 설정·바이너리 실패 확인. 모든 Unix 셸 구문 검사, `go build ./...`, `go test ./...`, `go test -race ./...`, `go vet ./...` 통과. Linux·macOS·Windows amd64 교차 빌드 통과. | Linux·Windows 네이티브 및 PowerShell 파서 미검증(PowerShell 없음); 교차 빌드는 실행 검증이 아니다. 설치 실패·구버전 모의, 공백 경로, 가짜 업스트림 중계와 비정상 종료 검증은 미실행. 2-2·2-3 및 현장 인수는 별도 작업. |
| 2026-11-23 | 원본 저장소 `main`, `2cabc88` 기반 미커밋 변경; macOS darwin/amd64, Go 1.27.0 | `README.md`, `cmd/decision-gateway/cli_integration_test.go`, 진행 기록 | Unix 셸 `sh -n` 통과. macOS 실행 스크립트의 공백 경로, 잘못된 옵션·누락 파일, `-check` 및 종료 코드 전달, 모의 구버전 Go·설치 및 빌드 실패 검증 통과. 기존 Go 감지 설치 스크립트 및 예시 설정 `--check` 통과(패키지 설치 없음). Linux/macOS/Windows의 amd64·arm64 교차 빌드 통과. 최종 코드에서 `go build ./...`, `go test ./... -count=1`, `go test -race ./... -count=1`, `go vet ./...` 통과. 격리 CLI 테스트에서 HTTPS 수신, 웹/API 경로, Host/CIDR 차단, 인증서 오류, 대상 교체·실패·복구를 확인했다. | 실제 Linux/Windows 실행과 PowerShell 구문 검사는 환경 부재로 미실행. 교차 빌드는 실행 검증이 아니다. macOS 시스템 신뢰 저장소를 변경하지 않아 실제 CLI의 HTTPS 업스트림 및 A/B API 키 주입은 미검증이며 HTTP 가짜 API 업스트림으로 대체했다. 현장 인수는 미수행. |
| 2026-11-23 | 원본 저장소 `main`, `2cabc88` 기반 미커밋 변경; macOS darwin/amd64, Go 1.27.0 | `scripts/`, `README.md`, `cmd/decision-gateway/scripts_contract_test.go`, 진행 기록 | 무인자 공통 스크립트의 필수 OS 인자 참조 오류를 수정하고 기존 루프백 JSON을 기본 설정으로 선택. `sh -n` 및 `scripts/run-unix.sh --check`, `scripts/macos/run.sh --check` 통과. 두 실행 스크립트의 무인자 전경 기동과 종료를 확인했으며 기본 주소 `/` 요청은 404 응답. 격리된 스크립트 계약 테스트 통과. 최종 변경본에서 `go build ./...`, `go test ./... -count=1`, `go test -race ./... -count=1`, `go vet ./...` 통과. 자동 빌드·설치 없음. | 기본 업스트림 8081이 없으면 중계 성공은 보장되지 않는다. Windows PowerShell 및 Linux 네이티브 실행은 환경 부재로 미검증. 앞선 HTTPS 업스트림/API 키 및 현장 인수 공백은 그대로 남는다. |
