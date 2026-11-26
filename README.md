# Decision Gateway

Decision Gateway는 하나의 HTTPS 주소로 웹 서비스와 OpenAI 호환 로컬 LLM API에 접근할 수 있도록 설계 중인 HTTP 게이트웨이입니다. 클라이언트는 업스트림의 주소, 포트, API 키를 알 필요 없이 Gateway를 통해 요청을 보냅니다.

현재 Go 기반 경로 중계 MVP를 실행할 수 있으며, Gateway 자체 인증은 아직 구현되지 않았습니다. 의사결정 모델을 이용한 최초 웹 접속 서비스 찾기는 선택적으로 사용할 수 있습니다.

## 빌드와 실행

### 데스크톱 관리 앱 (개발 중)

macOS와 Ubuntu 26.04용 로컬 관리 앱을 개발 중입니다. 아직 실제 GUI 인수와 보안 검증이 완료되지 않았으므로 운영용으로 사용하지 마세요. 기존 CLI는 독립적으로 사용할 수 있습니다.

앱의 범위와 미완료 항목은 [데스크톱 앱 계획](docs/design/desktop-management-plan.md)과 [진행 기록](docs/works/desktop-management-progress.md)을 참조하세요.

빌드에는 Go 1.26 이상과 Node.js/npm이 필요합니다. Linux에서는 Wails v3에 필요한 GTK·WebKitGTK 개발 라이브러리도 필요합니다. 저장소 루트에서 운영체제에 맞는 명령을 실행합니다.

```sh
# macOS
./scripts/macos/build.sh
./scripts/macos/run.sh

# Linux
./scripts/linux/build.sh
./scripts/linux/run.sh
```

새 설정과 루프백 예제의 기본 수신 주소는 `127.0.0.1:4040`입니다. 기존에 저장했거나 명시한 수신 주소는 자동 변경되지 않습니다.

기본 명령은 데스크톱 관리 앱을 빌드하고 실행합니다. 재빌드에 성공하면 이전 빌드는 `dist/desktop/` 아래에 보관됩니다. 앱이 실행 중이면 종료한 뒤 다시 시작해야 새 빌드가 적용됩니다. 사용자 설정은 OS 사용자 설정 디렉터리에 별도로 보관됩니다.

화면 없이 독립 실행하는 CLI는 `--cli`를 사용합니다. macOS와 Linux에서 다음과 같이 실행합니다.

```sh
./scripts/macos/build.sh --cli
./scripts/macos/run.sh --cli --check
./scripts/macos/run.sh --cli /path/to/config.json
```

Linux에서는 위 경로의 `macos`를 `linux`로 바꿉니다. CLI 설정을 생략하면 `examples/config.loopback.json`을 사용합니다. 기본 예시의 `/web`은 `127.0.0.1:8081`로 중계하므로 대상 서버가 실행 중이어야 합니다. 독립 CLI는 CGO 없이 빌드되므로 macOS Keychain 참조는 데스크톱 앱에서 실행할 때 사용할 수 있습니다.

Windows 데스크톱 앱은 아직 지원하지 않습니다. Windows CLI는 PowerShell에서 `./scripts/windows/build.ps1 -Cli`로 빌드하고 `./scripts/windows/run.ps1 -Cli -Check` 또는 `./scripts/windows/run.ps1 -Cli`로 실행합니다. CLI 빌드에는 Go 1.22 이상이 필요합니다.

사설 IP의 HTTP 및 HTTPS 업스트림을 등록할 수 있습니다. HTTP 연결에서는 API 키가 암호화되지 않고 전송됩니다. 외부 클라이언트의 접근은 비공개 HTTPS 설정과 인증서, 허용 CIDR을 준비해야 합니다. macOS 데스크톱 앱에서는 API 키를 Keychain에 저장할 수 있고, 기존 API 키 파일도 사용할 수 있습니다.

## 운영 및 설정 복구

운영자는 기동 전에 수신 주소와 공개 HTTPS 주소, 허용 클라이언트 CIDR, 대상 IP·포트, 서버 인증서의 신뢰 경로 및 방화벽 규칙을 확정합니다. `listen`은 수신 주소, `private.public_origin`은 클라이언트가 사용하는 HTTPS 주소이며 인증서가 그 호스트와 일치해야 합니다. `client_cidrs`는 접근 허용 범위입니다. 각 매핑의 `prefix`는 공개 경로이고 `target_url`은 대상, `type`은 서비스 유형입니다. `api_key_file`은 키 파일 경로이며 `api_key_ref`는 macOS Keychain 항목 참조입니다. 두 항목을 동시에 사용할 수 없습니다. `criteria`는 간이 모델 판단과 선택적으로 활성화한 최초 웹 접속 서비스 찾기에 사용하는 설명입니다. 예시 주소와 파일 경로는 실환경 값이 아닙니다.

전용 비관리자 서비스 계정과 비특권 포트를 사용하고, 설정과 백업 및 TLS 개인키·API 키 파일은 서비스 계정과 관리자에게 필요한 최소한의 접근만 허용합니다. 계정 생성이나 서비스 등록은 운영자의 승인 후 별도로 수행합니다. API 키는 명령줄, 예시, 로그에 넣지 않습니다.

1. 변경 전 설정과 인증서·개인키·API 키의 호환되는 이전 조합을 별도 권한으로 보호해 보관합니다. 새 설정과 참조 파일을 준비하고 서비스 계정의 읽기 권한을 확인합니다.
2. 서비스 계정으로 `decision-gateway -config <설정 파일> -check`를 실행합니다. 실패하면 기존 프로세스를 유지하고 실패 분류만 기록합니다.
3. 검증에 성공하면 기존 프로세스를 유예 종료하고 같은 계정으로 새 조합을 전경 기동합니다. 설정 변경은 재시작으로 적용됩니다. 테스트 대상에 한정해 기존 공개 URL에서 상태와 요청 ID를 확인합니다.
4. 새 조합의 기동 또는 중계가 실패하면 신규 프로세스를 종료하고 이전 설정과 참조 파일 조합으로 재기동한 뒤 같은 공개 URL을 다시 확인합니다. 중계 로그와 프로세스 종료 상태를 활용하고 본문·쿠키·토큰·키·내부 주소는 기록하지 않습니다.

## 요청 처리 방식

1. Gateway가 요청 경로를 등록된 공개 경로와 대조해 서비스 매핑을 선택합니다.
2. 선택한 매핑이 활성 상태인지 확인하고, 공개 접두사를 제거한 나머지 경로를 대상 서버로 전달합니다.
3. API 키가 등록된 경우 파일이나 macOS Keychain에서 키를 읽어 업스트림 인증 헤더에 적용하고 응답을 중계합니다.

웹 요청은 공개 경로가 유지되는 동안 같은 서비스로 전달됩니다. Gateway 자체의 사용자 인증은 아직 구현되지 않았습니다.

Open WebUI처럼 루트 경로에 고정된 웹 앱은 GUI에서 해당 웹 매핑의 **웹 앱 루트 경로 지원**을 켭니다. 접두사로 접속하면 Gateway 루트로 이동하며, 미등록 루트 경로는 해당 웹 서비스로 전달됩니다. 이 설정은 한 웹 매핑에만 사용할 수 있고 등록된 다른 접두사가 우선합니다. 같은 출처를 공유하므로 웹 서비스의 루트 쿠키와 다른 매핑 사이의 충돌을 고려해야 합니다. 다른 웹 매핑에서 시작된 공개 접두사 없는 후속 요청은 같은 Gateway 출처의 Referer가 해당 웹 매핑을 가리키면 그 서비스로 전달합니다. 명시적으로 등록된 경로는 항상 우선하며, Referer가 없거나 변조되는 환경까지 구분을 보장하지 않습니다. 웹 매핑은 WebSocket 업그레이드를 중계하며 연결 시간 제한은 현재 15분입니다.

### 로컬 의사결정 모델 (실험 중)

지원 모델은 **Vela-2.0-0.8B(기본)**와 **Kai-0.6B**입니다. 모델 관리와 실제 서비스 찾기에서 선택해 사용할 수 있으며, 선택을 변경하면 설정 저장·적용과 해당 모델 실행이 필요합니다. 기존 저장 설정의 모델 선택은 유지합니다. 서비스 찾기를 새로 켜거나 CLI에서 활성화한 `decision.model`을 생략하면 Vela 2.0을 기본으로 사용합니다. Sol-2B와 vela3-lite는 지원에서 제외했습니다. 기존 Sol 설정은 GUI에서 Vela 변경안을 저장·적용해야 하며, CLI 설정은 지원 모델로 수정해야 합니다. 기존 모델 캐시는 자동 삭제하지 않습니다.

macOS와 Linux의 모델 관리 화면에서 Vela-2.0-0.8B와 Kai-0.6B의 런타임 설치·모델 실행·상태 확인·종료·캐시 삭제를 요청할 수 있습니다. OS에 맞춰 `scripts/macos/model.sh` 또는 `scripts/linux/model.sh`를 선택합니다. 설치는 외부 공식 개발 채널 설치 프로그램을 실행하며, 최초 모델 실행은 컨테이너 이미지와 모델을 내려받습니다. Docker 또는 Podman과 충분한 메모리가 필요합니다. macOS는 Colima의 Docker를 기본으로 사용하며 Colima CPU·메모리는 GUI에서 확인·변경할 수 있습니다. 변경 시 Colima가 재시작되어 다른 컨테이너도 중지됩니다. Linux에서는 앱이 Docker가 있으면 우선 사용하고, 없으면 Podman을 선택합니다. `CONTAINER_RUNTIME=docker|podman`으로 지정할 수도 있습니다. 앱은 선택한 런타임 연결이 실패해도 다른 런타임으로 전환하지 않습니다. Linux에서 Docker·Podman 설치나 데몬 변경은 사용자가 준비해야 합니다. 실제 Linux 런타임 및 GUI 인수는 아직 완료되지 않았습니다.

두 모델은 현재 CPU 엔진으로 실행하며 Vela-2.0-0.8B는 CPU에서 수초가 걸릴 수 있습니다. Vela 2.0의 공식 최소 장치 메모리는 4 GiB이며, 앱은 컨테이너 여유를 고려해 6 GiB 할당을 권장합니다. 다른 모델로 전환하려면 기존 모델을 종료하고 선택한 모델을 실행하세요. 서비스 찾기에 저장·적용한 모델과 실행 모델이 일치해야 합니다. 모델 중지·불일치 시에도 등록 경로 중계는 유지됩니다. 보안 검사·본문 분석은 아직 연결되지 않았습니다.

간이 테스트는 편집 중인 활성 서비스의 공개 경로·선택 기준과 요청 경로·메서드를 모델에 전달하고 결과와 소요 시간을 표시합니다. 대상 서버 주소와 API 키는 전달하지 않으며 실제 중계 설정도 변경하지 않습니다.

모델 캐시는 `models/runtime-state/` 아래에 저장되며 Git에 포함되지 않습니다. 삭제는 선택한 모델의 캐시를 대상으로 하며 컨테이너 이미지나 vllm-sr 설치 파일은 남습니다. 모델 준비 제한은 2시간이며 작업 출력과 캐시 변화를 표시하지만, 진행 상태에 따른 제한시간 자동 연장은 아직 지원하지 않습니다. 모델을 실행하는 것만으로 Gateway에 연결되지는 않습니다. 개요 또는 모델 관리에서 모델을 선택하고 **설정 저장 및 적용**을 누른 뒤 해당 모델을 실행하세요. 설정이 아직 적용되지 않았거나 실행 모델이 다르면 화면의 안내에 따라 조치합니다. 웹 루트가 꺼져 있으면 등록되지 않은 웹 탐색에서 모델을 호출합니다. 웹 루트가 켜져 있어도 브라우저의 직접 주소 입력으로 판별되면 모델을 호출합니다. 브라우저가 필요한 탐색 정보를 제공하지 않는 경우에는 Gateway 주소의 `/__gateway/find`에서 경로를 입력합니다. 등록 경로와 API 요청 및 서비스 연결 후의 요청에는 모델을 사용하지 않습니다. 자세한 내용은 [모델 보관 안내](models/README.md)와 [GUI 계획](docs/design/gui-monitoring-security-plan.md)을 참조하세요.

## 구현 계획

- Go 단일 바이너리에서 `httputil.ReverseProxy`를 사용해 기본 HTTP 중계를 구현합니다.
- 요청 특성 추출과 Decision 인터페이스를 연결하고, 서비스별 접근 정책과 암호화된 연결 정보 저장소를 추가합니다.
- 일반 웹 서비스와 OpenAI 호환 LLM 서버의 호환성을 계속 검증합니다. 웹소켓과 SSE 기본 중계가 구현되어 있으며 다양한 실제 서비스·장시간 연결과 파일 전송은 추가 검증이 필요합니다.

## 설계 문서

`docs/design/`에는 설계서와 구현 계획을, `docs/works/`에는 작업 진행 및 검증 기록을 보관합니다. 기존 기록은 작성 당시의 상태를 나타냅니다.

- [Markdown 설계서](docs/design/decision_gateway_design.md)
- [Word 설계서](docs/design/decision_gateway_design.docx)
- [MVP 구현 계획](docs/design/decision_gateway_implementation_plan.md)
- [GUI·모니터링·민감 정보 관리 계획](docs/design/gui-monitoring-security-plan.md)
- [최초 접속 의사결정 및 주소 확인 계획](docs/design/initial-connection-decision-plan.md)
- [데스크톱 앱 진행 기록](docs/works/desktop-management-progress.md)
- [미구현 및 확인이 남은 작업](docs/works/remaining-work-2026-11-25.md)
