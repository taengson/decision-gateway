---
title: "Decision 기반 보안 중계 Gateway 설계서"
subtitle: "요청 특성에 따른 서비스 선택 · 암호화된 서버 정보 · 범용 HTTP 중계"
author: "설계 초안"
date: "2026-11-20"
lang: ko-KR
---

> **문서 상태:** v0.1 / 초기 개발 설계 초안  
> **기본 방향:** 단일 애플리케이션 우선, 선택적 외부·내부 Gateway 분리, 비대화형 Decision 모델 사용

> **2026-12-02 현행 구현 안내:** 아래 본문과 Word 설계본은 초기 설계 기준이다. 현재 서비스별 HTTPS·출처 호환·웹/API 목록과 상세 UI는 [매핑 설정 가이드](../usage/service-mapping-guide.md), [접속 관리 현황](access-management-plan.md), [데스크톱 진행 기록](../works/desktop-management-progress.md)을 따른다. 초기 설계의 인증·암호화 목표가 모두 구현됐다는 의미는 아니다.

# 1. 개요 및 핵심 결정

## 1.1 개발 목적

외부 클라이언트가 실제 서비스 서버의 **IP 주소·포트·API 키를 알지 못해도** 하나의 Gateway 주소로 웹 서비스와 로컬 LLM API에 접근하게 한다. Gateway는 HTTP 요청의 **구조적 특성**을 입력받는 Decision 모델로 적절한 서비스 ID를 선택하고, 보호된 설정에서 실제 연결 정보를 꺼내 서버에 접속하며 요청과 응답을 중계한다.

서버가 늘어날 때 프록시 코드를 계속 수정하기보다 **서비스 등록 정보 및 Decision 모델의 분류 정보**를 갱신하는 구조로 유지보수 비용을 줄이는 것이 두 번째 목표다.

## 1.2 확정한 설계 원칙

1. **비대화형 판단:** 사용자와 채팅하는 LLM 라우터가 아니다. Method, Host, Path, Header, Content-Type, 일부 JSON 필드 등 **기계적으로 추출한 요청 특성**으로 판단한다.
2. **Decision 모델은 선택만:** 결과는 등록된 `service_id`이며, IP·포트·API 키는 입력·출력하지 않는다.
3. **단일 설치가 기본:** 일반 사용자도 하나의 실행 애플리케이션으로 시작할 수 있어야 한다. 외부/내부 Gateway 분리는 보안 강화 옵션이다.
4. **암호화된 설정:** 저장된 서버 접속 정보는 암호화한다. 복호화 키는 설정 파일과 분리해 보관한다.
5. **최초 결정 후 직접 중계:** 웹 서비스에 한 번 진입한 뒤에는 후속 페이지·로그인·정적 파일 요청마다 Decision 모델을 다시 호출하지 않는다.
6. **최종 연결은 정책 검증:** Decision 결과가 올바른 등록 서비스인지, 호출자의 권한에 맞는지는 규칙 기반 정책이 검증한다.
7. **HTTP 중심으로 시작:** 웹 페이지, REST API, vLLM/OpenAI 호환 API, SSE, 파일 전송을 1차 대상으로 한다. WebSocket은 지원하되 별도 검증하며, 임의 TCP·UDP 프록시는 1차 범위에서 제외한다.

## 1.3 중요한 보안 기대치

**달성하려는 보호:** Gateway 외부에 실제 서버 연결 정보를 제공하지 않고, **암호화된 설정 파일만** 탈취된 경우 그 내용을 쉽게 읽을 수 없도록 하는 것.

**보장하지 못하는 보호:** 공격자가 실행 중인 Gateway 프로세스나 운영체제의 충분한 권한을 장악한 경우에는 복호화된 연결 정보·메모리·전송 데이터를 얻을 가능성이 남는다. Decision 모델 자체는 암호 기술이나 방화벽을 대체하지 않는다.

# 2. 전체 아키텍처

```mermaid
flowchart LR
    U[외부 클라이언트] --> F[Gateway 요청 수신·인증]
    F --> D[Decision 모델: 서비스 ID 선택]
    D --> P[권한·등록 정보 검증]
    P --> R[HTTP Relay Engine]
    V[(암호화된 서버 정보 Vault)] --> R
    R --> S[실제 웹 또는 LLM 서버]
    S --> R
    R --> U
```

**기본 배포:** 클라이언트 → 단일 Gateway(Decision Engine + Registry + Vault + Proxy) → 선택한 실제 서버.

**선택적 강화 배포:** 외부 Gateway(요청 분류)와 내부 Gateway(연결 정보·Relay)를 네트워크별로 분리한다. 일반 사용자에게 이중 배포를 필수로 요구하지 않는다.

## 2.1 모듈별 책임

| 구성 요소 | 주요 역할 | 반드시 지킬 경계 |
|---|---|---|
| Listener / Frontend | HTTPS 요청 수신, 외부 사용자 인증, 제한 정책 적용 | 임의 업스트림 URL 입력 금지 |
| Request Feature Extractor | Method·Host·Path·Content-Type·안전한 선택 필드 추출 | 비밀번호·쿠키·API 키를 모델 입력에서 배제 |
| Decision Engine | 등록 서비스 후보 중 `service_id` 선택 | 연결 정보·복호화 키에 접근 금지 |
| Route Binding / Cache | 서비스별 라우팅 고정 및 만료 처리 | 사용자 IP만으로 고정하지 않음 |
| Policy Validator | 결과 ID, 서비스 상태, 사용자 권한, 경로 규칙 확인 | 모델 판단을 곧바로 신뢰하지 않음 |
| Encrypted Registry / Vault | 등록 서비스 메타데이터 및 비밀정보 보호 | 암호문과 복호화 키 분리 |
| HTTP Relay / Proxy | 업스트림 연결, 헤더·쿠키·본문·스트림 중계 | 등록된 대상에만 연결, 비밀값 외부 출력 금지 |
| Observability | 요청 ID, 서비스 ID, 시간, 상태, 오류 집계 | 접속 비밀·민감 본문을 로그로 남기지 않음 |

# 3. 요청 처리 흐름 및 시퀀스

```mermaid
flowchart TD
    A[클라이언트 요청] --> B[인증·요청 특징 추출]
    B --> C{서비스 바인딩 또는 고정 경로 존재?}
    C -->|예| E[기존 서비스 ID]
    C -->|아니오| D[Decision 모델: 서비스 ID 반환]
    E --> F[권한 및 등록 정보 검증]
    D --> F
    F -->|거부| X[연결 차단]
    F -->|허용| G[Vault에서 실제 연결 정보 조회]
    G --> H[HTTP 중계 엔진]
    H --> I[실제 서버]
    I --> H
    H --> J[클라이언트 응답]
```

## 3.1 처리 단계

1. 외부 클라이언트가 Gateway의 HTTPS 주소로 요청한다.
2. Gateway가 사용자/클라이언트를 인증하고 요청의 크기·형식 등을 검사한다.
3. Host·Path 또는 이미 발급된 **서비스별 라우팅 바인딩**으로 목적지가 명확하면 Decision 모델을 생략한다.
4. 목적지가 불명확한 새 요청에 대해 **구조적 특징과 허용된 서비스 메타데이터**를 Decision 모델에 전달한다.
5. 모델은 `service_id`만 반환한다. 식별 실패·모호함이면 실패로 처리하며 임의로 선택하지 않는다.
6. Policy Validator가 호출자별 서비스 허가, 경로, 서버 상태 및 등록 여부를 다시 확인한다.
7. Registry에서 해당 `service_id`의 주소·포트를 조회하고 Vault에서 필요한 인증 값을 **Gateway 내부에서만** 얻는다.
8. Relay가 실제 서버와 연결한다. API 인증 헤더는 정책에 따라 안전하게 교체하고, 웹 로그인 관련 쿠키는 의도한 범위에서 전달한다.
9. Relay가 업스트림 응답(상태 코드·헤더·본문 또는 SSE)을 클라이언트로 스트리밍 중계한다.
10. 메타데이터만 로깅하고, 실패·타임아웃·취소 시 연결과 리소스를 정리한다.

## 3.2 로그인 및 웹 페이지의 라우팅 유지

웹 페이지 하나를 여는 동안에도 `/`, `/login`, `/css/app.css`, `/api/me` 등 **여러 개의 개별 HTTP 요청**이 발생한다. 따라서 **각 요청마다 Decision 재분류 금지**가 중요하다.

- 우선 적용: **서비스별 호스트명**(`app.gateway.example`) 또는 **고정 URL 접두사**(`/svc/app/...`)를 사용해 후속 요청을 결정론적으로 연결한다.
- 호스트명·경로로 식별할 수 없는 경우: Gateway가 **서명된 서비스 라우팅 토큰 또는 서비스별 매핑**을 활용하되, 이 정보는 로그인 세션과 분리한다.
- 모델 판단의 결과로 처음 선택한 서비스가 로그인 POST, 리다이렉트, 정적 자산, 같은 출처 API, WebSocket 요청까지 유지되어야 한다.
- 동일한 사용자라도 `/svc/web/`와 `/svc/llm/`을 동시에 사용할 수 있다. **사용자당 서버 하나로 고정하면 안 된다.**
- 서로 다른 서비스가 모두 `/login`이나 `/api`를 사용하는 경우, **요청 정보만으로 정확한 서비스를 식별할 수 없다.** 이때는 명시적 호스트/경로/서비스 토큰이 필요하다. Decision 모델의 추측으로 해결하지 않는다.

## 3.3 LLM API의 라우팅 유지

- OpenAI 호환 예: `POST /v1/chat/completions`의 JSON `model` 필드를 우선 서비스 식별 특성으로 사용한다.
- `stream: true`이면 SSE를 **버퍼링하지 않고 조각이 도착하는 대로** 전달한다. 장시간 추론, 클라이언트 취소, 프록시·업스트림 타임아웃을 별도 설정한다.
- 하나의 요청·스트림이 시작되면 중간에 다른 서버로 전환하지 않는다.
- 같은 모델 ID가 여러 서버에 있다면 등록된 후보 중 정상 서버를 정책에 따라 선택한다. Decision의 기능 분류와 부하 분산 로직은 분리할 수 있다.

# 4. 서비스 등록 정보와 Decision 인터페이스

## 4.1 서버 등록 데이터(예시)

메타데이터와 비밀정보를 논리적으로 분리한다. 아래 주소와 값은 **실제 환경 정보가 아닌 가상 예시**다.

```yaml
services:
  - id: "llm-qwen"
    type: "openai-compatible"
    match:
      methods: ["POST"]
      paths: ["/v1/chat/completions"]
      json_models: ["qwen-27b"]
    upstream:
      scheme: "http"
      host_ref: "enc://llm-qwen/host"
      port_ref: "enc://llm-qwen/port"
      auth_ref: "secret://llm-qwen/api-key"
    policy:
      allowed_methods: ["POST"]
      stream: "sse"
      timeout_profile: "long-inference"

  - id: "web-portal"
    type: "web"
    match:
      hosts: ["portal.gateway.example"]
      paths: ["/"]
    upstream:
      scheme: "https"
      host_ref: "enc://web-portal/host"
      port_ref: "enc://web-portal/port"
      auth_ref: null
    policy:
      allowed_methods: ["GET", "POST"]
      preserve_cookies: true
      session_affinity: "service-host"
```

**실제 구현 시:** `host_ref`, `port_ref` 등은 Vault 내부 식별자로 연결한다. 접근 제어, 인증 방식, 인증 헤더 매핑, 업스트림 TLS 검증, 허용 경로 등을 별도의 엄격한 스키마로 검증한다.

## 4.2 Decision 입력 예시(비대화형)

```json
{
  "request_features": {
    "method": "POST",
    "path": "/v1/chat/completions",
    "content_type": "application/json",
    "model_id": "qwen-27b",
    "is_stream": true
  },
  "candidate_services": [
    {"id": "llm-qwen", "type": "openai-compatible", "models": ["qwen-27b"]},
    {"id": "llm-flash", "type": "openai-compatible", "models": ["flash-fp8"]}
  ]
}
```

## 4.3 Decision 출력 스키마

```json
{
  "selected_service_id": "llm-qwen",
  "decision_status": "matched",
  "reason_code": "model_id_match"
}
```

- 허용 상태: `matched` / `no_match` / `ambiguous`.
- `selected_service_id`는 등록된 후보 ID에 정확히 일치할 때만 사용한다.
- 모델 신뢰도 숫자는 참고 자료일 뿐 실제 정확도나 접근 권한을 보장하지 않는다.
- **금지:** 모델이 반환한 임의 URL, 임의 IP·포트 또는 API 키를 그대로 사용해 연결하지 않는다.

# 5. 내부 연결 및 중계 엔진 설계

## 5.1 기술 선택

**권장 시작점: Go `net/http/httputil.ReverseProxy`.** 등록된 업스트림에 대한 HTTP 프록시를 구현하고, 서비스별 요청 변환·응답 필터·Transport 설정을 적용한다. 공식 구현에는 스트리밍 응답 및 업그레이드 연결(WebSocket 등) 지원이 있으나, 실제 서비스별 호환성 테스트는 필수다.

향후 요구가 커지면 Caddy/Envoy 등의 프록시와 연계하는 방식을 비교한다. 1차 목표는 작은 단일 실행 파일, 명확한 내부 인터페이스, 최소한의 종속성이다.

## 5.2 서비스 유형별 필수 처리

| 유형 | 기본 구현 | 위험/검증 포인트 |
|---|---|---|
| 일반 웹 | HTML·CSS·JS·이미지·REST 전달 | `Host`, 절대 URL, `Location`, Cookie Domain/Path, CSP/CORS |
| 로그인 웹 | 요청·응답 쿠키/리다이렉트 전달 | 동일 서비스 고정, `Set-Cookie`, HTTPS와 SameSite/Secure |
| OpenAI 호환 LLM | JSON POST, 상태 코드, 인증 헤더 매핑 | `Authorization` 덮어쓰기, 모델 ID 매핑, 긴 응답 시간 |
| SSE | 스트림 즉시 전달, 취소 전파 | 버퍼링, 타임아웃, 중간 장애 시 재시도 금지 |
| WebSocket | 최초 연결 대상 고정, Upgrade 중계 | 장시간 연결, Idle timeout, 인증 경계 |
| 파일 전송 | 업로드/다운로드 스트리밍 | 최대 크기, 속도 제한, 저장 없이 전송 |
| Raw TCP/UDP | **MVP 제외** | 프로토콜별 별도 중계 설계 필요 |

**웹 호환성 한계:** 서비스가 페이지·JavaScript 응답에 내부 주소를 직접 포함하거나 절대 URL을 고정해 둔 경우, 단순 HTTP 프록시만으로는 완전하게 은닉할 수 없다. 우선 백엔드의 외부 기준 URL 설정을 지원하고, 필요 시 `Location`·`Set-Cookie`를 제한적으로 재작성한다. 임의 HTML/JS 전체 문자열 치환은 깨짐·보안 위험 때문에 기본 기능으로 삼지 않는다.

## 5.3 Proxy 엔진 운영 규칙

- `service_id` → Registry → 검증된 업스트림 endpoint로만 연결한다.
- 업스트림 접근은 scheme/host/port 및 최종 DNS 해석 결과·리다이렉트 목적지를 검증하고, 원치 않는 재연결을 차단한다.
- 서비스별 Connection pool과 Transport 정책(연결/헤더/유휴 타임아웃, TLS, keep-alive)을 분리할 수 있게 한다.
- 업스트림에서 받은 내부 호스트 정보가 `Location`, 헤더, 에러에 나타나지 않게 점검한다.
- 비밀 인증 헤더는 **신뢰된 설정**에서 추가하며, 사용자가 보낸 임의 `X-Forwarded-*`·`Forwarded` 값은 신뢰된 경계에서 재작성한다.
- 클라이언트 취소 시 업스트림 컨텍스트를 취소한다. 응답이 시작된 뒤 자동 페일오버하지 않는다.
- POST 재시도는 중복 수행 위험이 있으므로 기본 비활성화한다. 다른 서버로 재시도하려면 멱등성·재생 가능성 확인이 필요하다.

# 6. 암호화 및 위협 모델

## 6.1 암호화 저장 설계

**2026-11-27 구현 기준:** 데스크톱 API 키는 비밀번호 기반 AES-256-GCM 보관함으로 저장한다. PBKDF2-HMAC-SHA256 60만 회로 도출한 키가 무작위 데이터 키를 보호하며, Gateway 전달은 상속 파이프다. Keychain 자동 조회·키 이전은 하지 않는다. 아래 OS 저장소 어댑터와 전체 Registry 암호화는 일반 아키텍처 후보이며 현재 구현 완료 범위가 아니다. 현재 암호화 대상은 API 키 값이고 서비스 주소·경로는 일반 설정에 남는다. 확정 UX·실패 제한·조회 재인증·검증 범위는 [API 키 보관함 기준 문서](api-key-vault.md)를 따른다.

- 서버 접속 정보 저장: 인증된 암호화 방식(예: **AES-256-GCM**)과 각 암호화 항목별 고유 nonce 사용.
- **암호문과 복호화 키를 같은 설정 파일에 두지 않는다.** 실행 파일에 마스터 키를 하드코딩하지 않는다.
- 기본 키 보관: Windows DPAPI, macOS Keychain, Linux 사용자 비밀 저장소 또는 관리자 제공 비밀값 등 OS·배포 방식에 맞춘 어댑터.
- 서버·헤드리스 Linux에서 OS 사용자 저장소 사용이 곤란할 수 있으므로 사용자 암호/운영체제 자격증명/외부 키 관리 중 하나를 선택할 수 있도록 설계한다.
- 복호화된 값은 사용 시에만 꺼내고 로그·오류·진단 데이터에 남기지 않는다. 단, 메모리 완전 소거는 일반 애플리케이션에서 보장하기 어렵다.
- 비밀정보 변경, 재암호화, 백업·복구, 키 분실 시 초기화 및 API 키 회전 절차를 별도로 마련한다.

## 6.2 침해 시나리오별 방어 범위

| 공격 상황 | 기대 효과 | 남는 위험 |
|---|---|---|
| 외부 요청자에게 서버 정보를 숨김 | Gateway 주소만 공개 | 응답 URL·오류·헤더로 노출 가능 |
| 암호화된 설정 파일만 유출 | 복호화 키가 없으면 읽기 어려움 | 약한 비밀번호·키 관리 실수 |
| 설정 + 실행 파일 복사 | 별도 OS 키가 보호되면 비밀 유지 가능 | 실행 파일·암호화 코드 자체는 비밀이 아님 |
| Decision 모델 오분류·조작 | 정책 검증으로 임의 대상 차단 | 허가된 서비스에 대한 오용 가능 |
| Gateway 실행 계정 탈취 | 효과 제한적 | 키 사용·메모리·프록시 기능 악용 가능 |
| OS 관리자 권한 탈취 | 효과 매우 제한적 | 키·프로세스·네트워크를 광범위하게 장악 가능 |

## 6.3 필수 보안 통제

1. **호출자 인증/서비스별 접근 권한:** 단순히 서비스가 존재한다는 이유로 누구나 이용하게 하지 않는다.
2. **고정 목적지 허용 목록:** HTTP 요청이나 모델 출력이 목적지 IP·포트를 직접 지정하지 못하도록 한다. SSRF 및 DNS rebinding 방어를 고려한다.
3. **최소 권한:** Gateway 계정·설정 파일·키 저장소의 권한을 최소화한다. 가능하면 업스트림 접근도 방화벽에서 제한한다.
4. **TLS:** 외부 접속은 HTTPS를 기본으로 하고, 내부 서버에도 상황에 맞게 TLS 검증 및 상호 인증을 지원한다.
5. **로그 비밀값 제거:** Authorization, Cookie, Set-Cookie, API 키, 본문 등은 기본 로그에서 제외한다.
6. **트래픽 보호:** 요청 크기 제한, Rate limit, 타임아웃, 연결 수 제한, 보안 업데이트를 제공한다.

# 7. 실패 처리 · 운영 및 확장

## 7.1 실패 처리 기준

| 상황 | 기본 동작 |
|---|---|
| Decision 결과 없음/모호함 | 404 또는 정책상 지정 오류; 임의 서버 선택 금지 |
| 미등록 서비스 ID 반환 | 연결 차단, 내부 오류 기록 |
| 호출자 권한 없음 | 403 반환 |
| 서버 장애/타임아웃 | 502/503/504 등 적절한 상태 반환 |
| 이미 SSE/WebSocket 응답 시작 후 끊김 | 연결 종료 및 오류 기록, 투명한 서버 변경 금지 |
| Vault 복호화 실패 | 503 또는 내부 서비스 오류, 비밀값 노출 금지 |
| 라우팅 캐시 무효화 | 다음 분류 또는 명확한 고정 경로 적용; 웹 로그인 흐름 영향 최소화 |

## 7.2 운영 정보

기본 관측 항목: `request_id`, `service_id`, 규칙/Decision 선택 여부, 업스트림 응답 상태, 지연, 타임아웃, 연결 수, SSE 취소율, 서비스별 장애율. 요청 원문과 복호화된 연결 정보를 저장하지 않는 것을 기본값으로 한다.

## 7.3 확장형(선택 사항)

일반 사용자에게 요구하지 않지만 보안 요구가 높은 환경에서는 **외부 Gateway(인증·분류)와 내부 Gateway(Vault·Proxy)** 를 별도 머신·네트워크 영역에 배치할 수 있다. 외부는 `service_id`만 전달하고, 내부가 접근을 독립적으로 검증하며 실제 서버에 연결한다. mTLS 또는 내부 발신 역방향 터널을 선택할 수 있다. **기본 MVP의 필수 조건은 아니다.**

# 8. 구현 단계와 인수 기준

## 8.1 단계별 개발

| 단계 | 개발 범위 | 완료 기준 |
|---|---|---|
| P0 - 핵심 중계 | Go HTTP Relay, 2개 가상 업스트림, 서비스 ID 선택 | 정상 상태/본문/헤더 전달, 미등록 ID 차단 |
| P1 - Decision 연동 | 요청 특성 추출, 모델 인터페이스, ID 검증 | 모델 결과에 따라 다른 서버 선택, 실패 시 안전 종료 |
| P2 - 설정 보안 | Vault 암호화, OS 키 어댑터, 권한·로그 제어 | 암호문만으로 정보 확인 불가, 키 분실·실패 처리 검증 |
| P3 - 실서비스 호환 | 웹 로그인/정적 파일/쿠키, vLLM JSON/SSE, 업로드 | 로그인 유지, SSE 실시간 출력, 취소 전파 |
| P4 - 안정화 | 캐시/바인딩, 상태 체크, Rate limit, 테스트 자동화 | 중복 POST 방지, 예외/부하/재시작 테스트 통과 |
| P5 - 확장(선택) | 외부·내부 Gateway 분리, 더 많은 프로토콜 | 독립 보안 경계 및 배포 방식 검증 |

## 8.2 최소 인수 테스트(반드시 수행)

- [ ] 서로 다른 두 서비스에 대한 구조적 요청을 Decision 모델이 구별한다.
- [ ] 반환된 `service_id` 이외의 IP·포트·URL 값으로 직접 접속하지 않는다.
- [ ] 실제 IP·포트·API 키가 클라이언트 응답과 애플리케이션 로그에 포함되지 않는다.
- [ ] 암호화된 설정 파일만 복사해도 비밀값을 복호화할 수 없다.
- [ ] 잘못된 키·미등록 ID·권한 부족 상태에서 연결이 차단된다.
- [ ] 웹 로그인 및 로그인 뒤 정적 파일/추가 API 요청이 동일 웹 서비스로 간다.
- [ ] 같은 클라이언트가 웹 서비스와 LLM API를 동시에 사용할 수 있다.
- [ ] vLLM/OpenAI 호환 API의 일반 JSON과 SSE가 정상 중계된다.
- [ ] WebSocket 연결이 성공하고 장시간 유지되는지 확인한다.
- [ ] 스트리밍 시작 후 장애 시 중복 요청·자동 서버 전환을 하지 않는다.
- [ ] 요청 중단·과도한 크기·대량 연결에 대응한다.
- [ ] 응답의 `Location`, 쿠키, 절대 URL, 오류 메시지에 내부 주소가 누출되지 않는지 점검한다.

# 9. 아직 결정해야 할 사항

1. **지원 플랫폼:** Windows/macOS/Linux를 동시에 대상으로 할지, Linux부터 개발할지.
2. **Decision 런타임:** 애플리케이션 내장 모델·별도 로컬 프로세스·플러그인 구조 중 선택. 외부 클라우드 모델 호출은 기본 전제로 두지 않는다.
3. **설치 UX:** 최초 서버 등록/키 입력, 키 백업 및 이동 시 재암호화 방법.
4. **서비스 식별 URL 정책:** 가상 호스트를 기본으로 할지, 경로 접두사를 기본으로 할지. 웹 로그인 및 정적 리소스 호환성은 이 선택에 크게 좌우된다.
5. **외부 사용자 인증:** Gateway API 토큰, 관리자 계정, 기존 인증 연계 등 구체화.
6. **Decision 모델 갱신:** 서버 등록 변경 시 후보 메타데이터 갱신·모델 튜닝·규칙 우선순위 정책.

**권장 초기 결정:** Go 단일 바이너리 + 로컬 Decision 엔진 인터페이스 + 서비스별 Host/Path 고정 라우팅 + 암호화된 설정 Vault + `httputil.ReverseProxy`로 MVP를 시작한다. 최초에는 **일반 웹 서비스 한 개와 OpenAI 호환 LLM 서버 한 개**로 호환성을 실증한다.

# 10. 참고 자료

- Go 표준 라이브러리, `net/http/httputil.ReverseProxy`: https://pkg.go.dev/net/http/httputil
- Go 소스, ReverseProxy의 스트리밍 및 Upgrade 처리: https://go.dev/src/net/http/httputil/reverseproxy.go
- OWASP, Server-Side Request Forgery Prevention Cheat Sheet: https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html

---

*이 문서는 아이디어를 실제 개발로 연결하기 위한 설계 초안이다. 보안 보증서나 검증 완료 구현 명세가 아니며, 운영 배포 전에 위협 모델과 실제 환경 테스트를 추가해야 한다.*
