# README 기능 화면

메인 README용 실제 프런트엔드 캡처다. 실서비스 설정·로그·키 대신 문서용 RPC fixture를 사용한다. 주소는 문서 예시용 대역과 `example.test`이며, API 키 원문은 존재하지 않는다. 화면의 실행 상태와 요청 수는 설명을 위한 예시다.

## 다시 캡처하기

프런트엔드 폴더에서 다음을 실행한다.

```sh
npm exec vite -- --config tests/vite.readme.config.mjs
```

`http://127.0.0.1:5185/tests/readme-preview.html`에서 각 탭을 열고 전체 페이지 JPEG로 캡처한다. 실제 `src/main.tsx`와 컴포넌트를 사용하며 별도 모형 UI를 만들지 않는다. fixture는 읽기 전용으로 설정 변경·모델 실행·키 조회 등 지원하지 않는 작업을 거부한다.

| 파일 | 화면 |
|---|---|
| `overview.jpg` | 개요와 실행 단계 |
| `services.jpg` | 웹·로컬 LLM 서비스 목록과 모델 별칭 설정 |
| `model-pool.jpg` | 로컬 LLM 모델 공통 주소와 후보 모델 설정 |
| `routes.jpg` | 인터페이스·기본 경로·등록 라우트 |
| `models.jpg` | 모델 선택·서비스 찾기 |
| `vault.jpg` | 잠금과 마스킹된 서비스 키 |
| `monitoring.jpg` | 요청 현황 → 24시간·운영 중심·실패/SSE 필터 |
| `usage.jpg` | 사용량 → 사무실 `192.0.2.0/24` 선택 |

`model-pool.jpg`는 서비스 설정에서 왼쪽 **로컬 LLM 서비스 → 모델 공통 주소**를 선택해 캡처한다. 문서 fixture는 공통 주소에 두 개의 예시 모델을 연결한다.

사용량의 네트워크 예시는 화면에서 이름과 대역을 등록하고 선택한다. 요청 현황은 저장 로그 fixture의 가상 기록을 사용한다. 문서 예시 UI를 캡처했으며 실제 플랫폼·실서비스 인수 결과를 뜻하지 않는다.
