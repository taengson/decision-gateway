# 빌드·실행 및 설정 복구

[프로젝트 소개](../../README.md) · [서비스 매핑](service-mapping-guide.md) · [모델 관리](../../models/README.md) · [남은 작업](../works/remaining-work-2026-11-25.md)

## 빌드와 실행

### 데스크톱 관리 앱 (개발 중)

macOS와 Ubuntu 26.04용 로컬 관리 앱을 개발 중입니다. 아직 실제 GUI 인수와 보안 검증이 완료되지 않았으므로 운영용으로 사용하지 마세요. 기존 CLI는 독립적으로 사용할 수 있습니다.

앱의 범위와 미완료 항목은 [데스크톱 앱 계획](../design/desktop-management-plan.md)과 [진행 기록](../works/desktop-management-progress.md)을 참조하세요.

빌드에는 Go 1.26 이상과 Node.js/npm이 필요합니다. Linux에서는 Wails v3에 필요한 GTK·WebKitGTK 개발 라이브러리도 필요합니다. 저장소 루트에서 운영체제에 맞는 명령을 실행합니다.

macOS 데스크톱 빌드는 최소 버전 목표를 macOS 13.0으로 설정합니다. macOS 13에서의 실제 앱 동작은 아직 검증하지 않았습니다.

macOS 빌드는 C 컴파일과 링크의 최소 버전을 일치시킵니다. 프런트엔드 의존성의 `esbuild`·`fsevents` 설치 스크립트는 실행하지 않도록 명시되어 있으며, 현재 잠금 파일의 패키지로 빌드를 확인했습니다. 의존성 변경 시 각 플랫폼에서 다시 확인해야 합니다.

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

Linux에서는 위 경로의 `macos`를 `linux`로 바꿉니다. CLI 설정을 생략하면 `examples/config.loopback.json`을 사용합니다. 기본 예시의 `/web`은 `127.0.0.1:8081`로 중계하므로 대상 서버가 실행 중이어야 합니다. 독립 CLI는 CGO 없이 빌드되므로 기존 macOS Keychain 참조를 읽지 못합니다. GUI에서도 기존 참조는 자동으로 읽지 않으며 새 보관함에 API 키를 다시 입력해야 합니다.

Windows 데스크톱 앱은 아직 지원하지 않습니다. Windows CLI는 PowerShell에서 `./scripts/windows/build.ps1 -Cli`로 빌드하고 `./scripts/windows/run.ps1 -Cli -Check` 또는 `./scripts/windows/run.ps1 -Cli`로 실행합니다. CLI 빌드에는 Go 1.22 이상이 필요합니다.

## 설정 교체와 복구

전용 비관리자 서비스 계정과 비특권 포트를 사용하고, 설정과 백업 및 TLS 개인키·API 키 파일은 서비스 계정과 관리자에게 필요한 최소한의 접근만 허용합니다. 계정 생성이나 서비스 등록은 운영자의 승인 후 별도로 수행합니다. API 키는 명령줄, 예시, 로그에 넣지 않습니다.

1. 변경 전 설정과 인증서·개인키·API 키의 호환되는 이전 조합을 별도 권한으로 보호해 보관합니다. 새 설정과 참조 파일을 준비하고 서비스 계정의 읽기 권한을 확인합니다.
2. 서비스 계정으로 `decision-gateway -config <설정 파일> -check`를 실행합니다. 실패하면 기존 프로세스를 유지하고 실패 분류만 기록합니다.
3. 검증에 성공하면 기존 프로세스를 유예 종료하고 같은 계정으로 새 조합을 전경 기동합니다. 설정 변경은 재시작으로 적용됩니다. 테스트 대상에 한정해 기존 공개 URL에서 상태와 요청 ID를 확인합니다.
4. 새 조합의 기동 또는 중계가 실패하면 신규 프로세스를 종료하고 이전 설정과 참조 파일 조합으로 재기동한 뒤 같은 공개 URL을 다시 확인합니다. 중계 로그와 프로세스 종료 상태를 활용하고 본문·쿠키·토큰·키·내부 주소는 기록하지 않습니다.

## 기능별 안내

서비스 접속·HTTPS·로그인 호환은 [매핑 가이드](service-mapping-guide.md), API 키는 [보관함 정책](../design/api-key-vault.md), 요청 현황·사용량은 [모니터링 문서](../design/request-monitoring-plan.md)를 참고하세요. 현재 사설망 수신에는 Gateway 사용자 인증과 IP 허용 목록이 없으며, HTTP 구간은 암호화되지 않습니다. 자동 로그 보존·정리는 아직 제공하지 않습니다.
