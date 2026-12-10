#!/usr/bin/env python3
"""Run two visible demo sites behind HAProxy until interrupted."""
import argparse
import html
import http.server
import shutil
import subprocess
import tempfile
import threading
from pathlib import Path
from urllib.parse import urlsplit


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        path = urlsplit(self.path).path
        label = self.server.label
        if path == "/go":
            self.send_response(302)
            self.send_header("Location", "/result")
            self.end_headers()
            return
        if path == "/style.css":
            content = f"body{{font:18px system-ui;margin:3rem;background:{self.server.color}}} a{{color:#123}}".encode()
            mime = "text/css"
        elif path in ("/", "/result"):
            content = f'''<!doctype html><html lang="ko"><meta charset="utf-8">
<link rel="stylesheet" href="/style.css"><title>{label} 테스트</title>
<h1>{label} 테스트 서비스</h1><p>이 화면은 {label} 서버가 응답했습니다.</p>
<p>서버가 받은 경로: <code>{html.escape(self.path)}</code></p>
<p><a href="/go">리다이렉트 테스트</a> · <a href="/">첫 화면</a></p>
<p>주소 표시줄의 호스트 이름을 바꾸어 다른 서비스를 확인하세요.</p></html>'''.encode()
            mime = "text/html; charset=utf-8"
        else:
            content = f"{label}: {self.path}\n".encode()
            mime = "text/plain; charset=utf-8"
        self.send_response(200)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(content)))
        self.end_headers()
        self.wfile.write(content)

    def log_message(self, fmt, *args):
        print(f"[{self.server.label}] {fmt % args}", flush=True)


def main():
    parser = argparse.ArgumentParser(description="브라우저에서 확인하는 HAProxy 실험")
    parser.add_argument("--port", type=int, default=18080, help="HAProxy 포트 (기본: 18080)")
    args = parser.parse_args()
    executable = shutil.which("haproxy")
    if not executable:
        parser.error("HAProxy를 찾을 수 없습니다. 먼저 설치하세요.")
    servers = []
    process = None
    try:
        for label, color in (("MAIL", "#e6f5ed"), ("JIRA", "#e8efff")):
            server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
            server.label, server.color = label, color
            threading.Thread(target=server.serve_forever, daemon=True).start()
            servers.append(server)
        with tempfile.TemporaryDirectory(prefix="haproxy-manual-") as tmp:
            config = Path(tmp) / "haproxy.cfg"
            config.write_text(f'''defaults
    mode http
    timeout connect 2s
    timeout client 30s
    timeout server 30s
    retries 0
frontend browser
    bind 127.0.0.1:{args.port}
    acl mail hdr(host),lower,field(1,:) -m str mail.localhost
    acl jira hdr(host),lower,field(1,:) -m str jira.localhost
    http-request return status 404 content-type text/plain string "Unknown host" if !mail !jira
    use_backend mail_server if mail
    use_backend jira_server if jira
backend mail_server
    server mail 127.0.0.1:{servers[0].server_port}
backend jira_server
    server jira 127.0.0.1:{servers[1].server_port}
''')
            subprocess.run([executable, "-c", "-f", str(config)], check=True)
            process = subprocess.Popen([executable, "-db", "-f", str(config)])
            try:
                process.wait(timeout=0.5)
            except subprocess.TimeoutExpired:
                pass
            else:
                raise RuntimeError("HAProxy를 시작하지 못했습니다. 포트가 사용 중인지 확인하세요.")
            print(f"\nMAIL: http://mail.localhost:{args.port}/", flush=True)
            print(f"JIRA: http://jira.localhost:{args.port}/", flush=True)
            print(f"미등록: http://localhost:{args.port}/", flush=True)
            print("브라우저에서 확인하세요. 종료: Ctrl+C", flush=True)
            process.wait()
            if process.returncode:
                raise RuntimeError(f"HAProxy가 종료됐습니다: {process.returncode}")
    except KeyboardInterrupt:
        print("\n실험을 종료합니다.")
    finally:
        if process is not None and process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=3)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
        for server in servers:
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    main()
