# HAProxy 로컬 라우팅 실험

## 브라우저에서 직접 확인

```sh
python3 experiments/haproxy/manual.py
```

터미널을 열어 둔 채 브라우저에서 다음 주소를 연다.

- http://mail.localhost:18080/ — 초록색 MAIL 화면
- http://jira.localhost:18080/ — 파란색 JIRA 화면
- http://localhost:18080/ — 등록되지 않은 호스트에 대한 404 응답

각 화면의 리다이렉트 링크를 누르면 같은 서비스의 `/result`로 이동한다. 스타일 파일도 서비스별로 전달된다. 터미널에 각 서버가 받은 요청이 표시된다. 종료하려면 터미널에서 Ctrl+C를 누른다. 18080 포트가 이미 사용 중이면 `python3 experiments/haproxy/manual.py --port 18081`처럼 다른 포트를 지정한다. localhost 하위 도메인이 해석되지 않는 환경에서는 브라우저 또는 시스템의 DNS 설정이 필요할 수 있다.

이 화면들은 가짜 서비스이며 로그인·HTTPS와 실제 서비스 호환성은 확인하지 않는다.

## 실제 서비스 수동 확인

`real-service.cfg`는 `192.168.20.242:12200`으로 전달하는 로컬 전용 실험 설정이다. 실행:

```sh
haproxy -c -f experiments/haproxy/real-service.cfg
haproxy -db -f experiments/haproxy/real-service.cfg
```

브라우저에서 http://localhost:18081/ 을 열고 서비스의 화면과 기능을 직접 확인한다. Ctrl+C로 종료한다. 원래 서버 주소와 브라우저 쿠키·오리진이 달라지므로 로그인이나 리다이렉트 호환성은 별도로 확인해야 한다. 이 구성은 HTTP이며 로컬 기기에서만 접근할 수 있다.

진행 이벤트가 오래 오지 않는 작업을 살펴보기 위해 클라이언트·서버 비활성 타임아웃을 30분으로 설정했다. 실시간 연결 종료의 원인이 이 타임아웃인지와 실제 서비스의 상태 표시 오류가 해결되는지는 별도로 확인해야 한다.

## 자동 검증

기존 앱이나 실제 서비스 설정을 변경하지 않고 HAProxy의 HTTP 경로·호스트 분기를 확인한다. Python 3과 실행 경로에 설치된 HAProxy가 필요하다.

```sh
python3 experiments/haproxy/test.py
```

스크립트는 로컬 루프백에 가상 MAIL·JIRA 서버와 HAProxy를 임시 포트로 실행한다. 생성한 임시 설정을 `haproxy -c`로 검사하고, 경로 접두사 제거·호스트 분기·알 수 없는 요청·백엔드 중지 시 응답을 확인한 뒤 프로세스와 임시 파일을 정리한다. 실패하면 0이 아닌 종료 코드를 반환한다.

이 실험은 HTTP 요청의 기초 분기만 검증한다. 실제 서비스, 브라우저 로그인과 쿠키, 리다이렉트, HTTPS 인증서, WebSocket 및 외부 네트워크 접근은 별도 검증이 필요하다. 테스트 서버의 이름은 실제 메일 및 Jira 제품을 의미하지 않는다.
