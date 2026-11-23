# Decision Gateway

Decision Gateway는 하나의 HTTPS 주소로 웹 서비스와 OpenAI 호환 로컬 LLM API에 접근할 수 있도록 설계 중인 HTTP 게이트웨이입니다. 클라이언트는 업스트림의 주소, 포트, API 키를 알 필요 없이 Gateway를 통해 요청을 보냅니다.

현재 Go 기반 경로 중계 MVP를 실행할 수 있으며, 인증 및 Decision 엔진 등은 아직 설계 단계입니다.

## 빌드와 실행

### 데스크톱 관리 앱 (개발 중)

macOS와 Ubuntu 26.04용 로컬 관리 앱을 개발 중입니다. 아직 실제 GUI 인수와 보안 검증이 완료되지 않았으므로 운영용으로 사용하지 마세요. 기존 CLI는 독립적으로 사용할 수 있습니다.

앱의 범위와 미완료 항목은 [데스크톱 앱 계획](docs/works/desktop-management-plan.md)과 [진행 기록](docs/works/desktop-management-progress.md)을 참조하세요.

빌드에는 Go 1.26 이상과 Node.js/npm이 필요하며, Ubuntu에서는 Wails v3에 필요한 GTK·WebKitGTK 개발 라이브러리가 필요합니다. 의존성 설치는 운영자가 직접 수행합니다. 저장소 루트에서 `./scripts/desktop/build.sh`로 빌드하고 `./scripts/desktop/run.sh`로 실행합니다. 기존 빌드 결과가 있다면 보존을 위해 덮어쓰지 않으므로, 재빌드 전 해당 산출물을 직접 이동하거나 제거해야 합니다. 사용자 설정은 OS 사용자 설정 디렉터리에 별도로 보관됩니다. 앱은 Go나 Node 개발 서버 없이 실행되며 서명·공증 및 자동 업데이트는 제공하지 않습니다.

소스 빌드에는 Go 1.22 이상이 필요합니다. 설치 스크립트는 명시적으로 실행할 때만 패키지 관리자를 사용합니다. 실행에는 Go가 필요하지 않습니다. Linux 자동 설치는 Ubuntu/Debian만 지원하며, 다른 배포판은 Go를 직접 설치하면 빌드·실행 스크립트를 사용할 수 있습니다. macOS는 기존 Homebrew, Windows는 기존 winget이 필요합니다.

저장소 루트에서 최초 실행하는 예 (Linux/macOS):

```sh
./scripts/build-unix.sh
./scripts/run-unix.sh --check
./scripts/run-unix.sh
```

```powershell
./scripts/windows/build.ps1
./scripts/windows/run.ps1 -Check
./scripts/windows/run.ps1
```

산출물은 `dist/<os>-<arch>/decision-gateway` (Windows는 `.exe`)에 저장됩니다. 미리 빌드된 바이너리는 `--binary /path/to/decision-gateway` 또는 PowerShell `-Binary 'C:\path\decision-gateway.exe'`로 지정합니다. 설정과 바이너리의 상대 경로는 실행한 디렉터리 기준이며 앱의 작업 디렉터리는 변경되지 않습니다. 실행 정책은 변경하지 않습니다.

Linux와 macOS에서는 기존 `scripts/linux/build.sh`, `scripts/linux/run.sh` 또는 `scripts/macos/build.sh`, `scripts/macos/run.sh`도 사용할 수 있습니다. 설정을 생략하면 호출 디렉터리와 무관하게 `examples/config.loopback.json`을 사용합니다. 이 예시는 `127.0.0.1:8080`에서 수신하고 `/web` 요청을 `127.0.0.1:8081`로 전달합니다. 게이트웨이 기동과 중계 성공은 다르며, 해당 업스트림이 없으면 `/web` 요청은 502가 될 수 있습니다. 예시를 수정할 수 있지만 실제 환경 설정은 별도 파일로 보관하고 `./scripts/run-unix.sh /path/to/config.json` 또는 `./scripts/windows/run.ps1 C:\path\config.json`처럼 명시하는 것을 권장합니다. 바이너리가 없으면 안내된 빌드 명령을 먼저 실행하세요. 실행 스크립트는 자동 빌드하거나 Go를 설치하지 않습니다.

루프백 예시는 가상 업스트림을 사용합니다. `examples/config.private.example.json`은 실제 인증서·키와 환경 설정을 준비하기 전에는 기동할 수 없는 템플릿입니다. 원격 업스트림은 숫자 IP와 HTTPS 및 명시적 포트가 필요합니다. 공개 HTTPS Host와 포트, 허용 클라이언트 CIDR을 실제 환경에 맞게 설정하고 인증서 신뢰를 별도로 구성하세요. `cert_file`, `key_file` 상대 경로는 앱 작업 디렉터리 기준이고 `api_key_file`은 설정 파일 디렉터리 기준입니다. API 키 파일은 일반 파일이어야 하며 그룹·기타 사용자 권한이 없어야 합니다. 설정과 개인키 및 API 키의 접근을 최소화하고, 비관리자 전용 계정과 비특권 포트를 사용하세요. CIDR 제한은 인증이나 방화벽을 대체하지 않습니다.

## 운영 및 설정 복구

운영자는 기동 전에 수신 주소와 공개 HTTPS 주소, 허용 클라이언트 CIDR, 대상 IP·포트, 서버 인증서의 신뢰 경로 및 방화벽 규칙을 확정합니다. `listen`은 수신 주소, `private.public_origin`은 클라이언트가 사용하는 HTTPS 주소이며 인증서가 그 호스트와 일치해야 합니다. `client_cidrs`는 접근 허용 범위입니다. 각 매핑의 `prefix`는 공개 경로이고 `target_url`은 대상, `type`은 서비스 유형, 선택적인 `api_key_file`은 해당 서비스의 키 파일입니다. 예시 주소와 파일 경로는 실환경 값이 아닙니다.

전용 비관리자 서비스 계정과 비특권 포트를 사용하고, 설정과 백업 및 TLS 개인키·API 키 파일은 서비스 계정과 관리자에게 필요한 최소한의 접근만 허용합니다. 계정 생성이나 서비스 등록은 운영자의 승인 후 별도로 수행합니다. API 키는 명령줄, 예시, 로그에 넣지 않습니다.

1. 변경 전 설정과 인증서·개인키·API 키의 호환되는 이전 조합을 별도 권한으로 보호해 보관합니다. 새 설정과 참조 파일을 준비하고 서비스 계정의 읽기 권한을 확인합니다.
2. 서비스 계정으로 `decision-gateway -config <설정 파일> -check`를 실행합니다. 실패하면 기존 프로세스를 유지하고 실패 분류만 기록합니다.
3. 검증에 성공하면 기존 프로세스를 유예 종료하고 같은 계정으로 새 조합을 전경 기동합니다. 설정 변경은 재시작으로 적용됩니다. 테스트 대상에 한정해 기존 공개 URL에서 상태와 요청 ID를 확인합니다.
4. 새 조합의 기동 또는 중계가 실패하면 신규 프로세스를 종료하고 이전 설정과 참조 파일 조합으로 재기동한 뒤 같은 공개 URL을 다시 확인합니다. 중계 로그와 프로세스 종료 상태를 활용하고 본문·쿠키·토큰·키·내부 주소는 기록하지 않습니다.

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
