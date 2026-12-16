# Decision Gateway

**하나의 Gateway로 웹 서비스와 OpenAI 호환 LLM API를 연결하고 관리합니다.**

서비스마다 다른 접속 주소와 API 키를 데스크톱 앱에서 관리하고, 클라이언트에는 Gateway의 공개 주소를 제공합니다. 대상 서버가 바뀌어도 공개 경로를 유지할 수 있습니다.

- **웹·로컬 LLM 중계** — 서비스별 경로·호스트·포트와 HTTPS 연결
- **공통 모델 주소** — 여러 로컬 LLM의 별칭을 한 주소에서 선택하고 `auto` 요청을 IP별로 배정
- **로컬 관리** — 서비스 설정, 암호화 API 키 보관함, 의사결정 모델
- **이용 현황 확인** — 서비스·네트워크별 사용량과 과거 요청 조회

## 한눈에 시작 상태 확인

저장된 설정과 보관함·모델·Gateway의 상태를 확인하고 시작·중지·재시작합니다.

![Gateway 개요와 단계별 실행 상태](docs/screenshots/overview.jpg)

## 여러 모델을 하나의 주소로 연결

로컬 LLM 서비스에 등록한 모델 별칭을 공통 주소에 모읍니다. 클라이언트는 별칭을 직접 선택하거나 `auto`를 사용할 수 있습니다. 공통 주소 설정에서 IP 유지 시간과 연결 방식을 지정합니다. 기본 방식인 `상태 배정`은 연결 가능한 후보 중 vLLM의 처리·대기 요청 수 합계가 가장 적은 모델을 선택합니다. `순환 배정`은 연결 가능한 후보를 순서대로 선택합니다. 상태 수치를 확인할 수 있는 후보가 없으면 순환 배정으로 대체합니다. 연결 가능한 후보가 없으면 `503`을 반환합니다. 같은 IP는 설정한 유휴 시간 동안 같은 모델에 연결됩니다. 유휴 시간은 1~4분은 1분 단위, 5~55분은 5분 단위로 지정할 수 있습니다. 상태 배정에서는 후보별 **✓** 버튼으로 상태를 시험할 수 있으며, 실행 중인 IP별 배정 확인과 초기화도 이 설정에서 할 수 있습니다. 설정을 저장하고 Gateway에 적용한 뒤 연결하세요.

![로컬 LLM 모델 공통 주소와 후보 모델 설정](docs/screenshots/model-pool.jpg)

[공통 모델 주소 설정과 접속 방법](docs/design/llm-pool.md)을 확인하세요.

## 주요 기능

아래는 **예시 설정과 가상 요청 데이터로 캡처한 실제 UI**입니다. 이미지를 누르면 크게 볼 수 있습니다.

<table>
<tr>
<td width="50%" valign="top">
<strong>서비스 설정</strong>
<p>웹·로컬 LLM 서비스를 등록하고 접속 방식과 HTTPS를 설정합니다.</p>
<a href="docs/screenshots/services.jpg"><img src="docs/screenshots/services.jpg" alt="웹·로컬 LLM 서비스 목록과 서비스 상세 설정" width="480"></a>
</td>
<td width="50%" valign="top">
<strong>라우트 관리</strong>
<p>네트워크 경로를 확인하고 필요한 경로를 추가합니다.</p>
<a href="docs/screenshots/routes.jpg"><img src="docs/screenshots/routes.jpg" alt="네트워크 인터페이스와 등록 라우트" width="480"></a>
</td>
</tr>
<tr>
<td valign="top">
<strong>사용량</strong>
<p>네트워크 대역을 선택하고 서비스별 요청량을 비교합니다.</p>
<a href="docs/screenshots/usage.jpg"><img src="docs/screenshots/usage.jpg" alt="대역별 사용량 요약과 서비스별 라인 그래프" width="480"></a>
</td>
<td valign="top">
<strong>요청 모니터링</strong>
<p>실시간·24시간·7일 기록에서 오류와 개별 요청, IP별 모델 토큰 사용량을 확인합니다.</p>
<a href="docs/screenshots/monitoring.jpg"><img src="docs/screenshots/monitoring.jpg" alt="기간·결과 필터와 요청 그래프·상세 목록" width="480"></a>
</td>
</tr>
<tr>
<td valign="top">
<strong>로컬 모델</strong>
<p>macOS·Linux에서 Vela·Kai 모델을 관리하고 최초 웹 접속의 서비스 찾기에 활용합니다.</p>
<a href="docs/screenshots/models.jpg"><img src="docs/screenshots/models.jpg" alt="의사결정 모델 선택과 서비스 찾기" width="480"></a>
</td>
<td valign="top">
<strong>API 키 보관함</strong>
<p>서비스별 키를 암호화해 보관하고 비밀번호로 잠금·조회합니다.</p>
<a href="docs/screenshots/vault.jpg"><img src="docs/screenshots/vault.jpg" alt="보관함 잠금과 서비스별 API 키 관리" width="480"></a>
</td>
</tr>
</table>

## 빠른 시작

데스크톱 빌드에는 **Go 1.26 이상과 Node.js/npm**이 필요합니다. 운영체제에 맞는 명령을 저장소 루트에서 실행하세요.

### macOS

```sh
./scripts/macos/build.sh
./scripts/macos/run.sh
```

### Linux

GTK·WebKitGTK 개발 라이브러리도 필요합니다. 자세한 내용은 [빌드·운영 가이드](docs/usage/build-and-operations.md)를 참고하세요.

```sh
./scripts/linux/build.sh
./scripts/linux/run.sh
```

### Windows

Microsoft Edge WebView2 Runtime이 필요합니다. **PowerShell**에서 다음 명령으로 빌드하고 실행하세요.

```powershell
.\scripts\windows\build.ps1
.\scripts\windows\run.ps1
```

macOS·Linux·Windows 데스크톱 앱을 개발 중입니다. Windows에서는 사용자가 앱 동작을 확인했으며, 의사결정 모델 연결은 아직 확인하지 못했습니다. Windows의 모델 자동 관리는 아직 지원하지 않습니다. 관리자 인증을 통한 라우트 적용 등 전체 검증은 추가로 필요합니다. 플랫폼별 필수 조건과 CLI 실행은 [빌드·운영 가이드](docs/usage/build-and-operations.md)를 참고하세요.

현재 개발 중이며 Gateway 자체 사용자 인증은 아직 지원하지 않습니다. 플랫폼별 검증 범위와 미완료 기능은 [남은 작업](docs/works/remaining-work-2026-11-25.md)에 정리되어 있습니다.

## 앞으로의 방향

Decision Gateway의 기본 웹·로컬 LLM API 중계를 간결하게 제공하고, 필요할 때 외부 프로그램을 선택·설치·연결하여 확장하는 방향을 계획하고 있습니다. 확장 프로그램 목록과 설치 지원은 **아직 구현되지 않았습니다**. 구성과 검토 과제는 [기본 중계와 선택형 확장 방향](docs/design/base-gateway-and-extensions.md)을 참고하세요.

## 더 알아보기

- [서비스 등록·접속 방식·HTTPS](docs/usage/service-mapping-guide.md)
- [공통 모델 주소 설정과 선택 정책](docs/design/llm-pool.md)
- [로컬 모델 관리](models/README.md) · [API 키 보관함](docs/design/api-key-vault.md)
- [요청 현황·사용량과 저장 정책](docs/design/request-monitoring-plan.md)
- [설계와 구조](docs/design/decision_gateway_design.md) · [선택형 확장 방향](docs/design/base-gateway-and-extensions.md) · [작업 기록](docs/works/desktop-management-progress.md)
