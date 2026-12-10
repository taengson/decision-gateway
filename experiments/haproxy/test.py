#!/usr/bin/env python3
"""Run an isolated HAProxy routing experiment using only local processes."""
import contextlib
import http.client
import http.server
import shutil
import socket
import subprocess
import tempfile
import threading
import time
from pathlib import Path


def port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body = f"{self.server.label} {self.path}\n".encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


def request(proxy_port, path, host="localhost"):
    conn = http.client.HTTPConnection("127.0.0.1", proxy_port, timeout=2)
    try:
        conn.request("GET", path, headers={"Host": host})
        response = conn.getresponse()
        return response.status, response.read().decode()
    finally:
        conn.close()


def main():
    executable = shutil.which("haproxy")
    if not executable:
        raise SystemExit("HAProxy가 필요합니다. 설치 후 다시 실행하세요.")
    servers = []
    process = None
    with tempfile.TemporaryDirectory(prefix="haproxy-experiment-") as tmp:
        try:
            for label in ("MAIL", "JIRA"):
                server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
                server.label = label
                threading.Thread(target=server.serve_forever, daemon=True).start()
                servers.append(server)
            mail_port, jira_port = (s.server_port for s in servers)
            path_port = port()
            host_port = port()
            while host_port == path_port:
                host_port = port()
            config = Path(tmp) / "haproxy.cfg"
            config.write_text(f"""global
    log stdout format raw local0
defaults
    mode http
    retries 0
    timeout connect 1s
    timeout client 5s
    timeout server 5s
frontend by_path
    bind 127.0.0.1:{path_port}
    acl mail_path path /mail
    acl mail_path path_beg /mail/
    acl jira_path path /jira
    acl jira_path path_beg /jira/
    http-request return status 404 content-type text/plain string "unknown service" if !mail_path !jira_path
    use_backend mail_path_backend if mail_path
    use_backend jira_path_backend if jira_path
backend mail_path_backend
    http-request set-path %[path,regsub(^/mail/?,/)]
    server mail 127.0.0.1:{mail_port}
backend jira_path_backend
    http-request set-path %[path,regsub(^/jira/?,/)]
    server jira 127.0.0.1:{jira_port}
frontend by_host
    bind 127.0.0.1:{host_port}
    acl mail_host hdr(host),lower,field(1,:) -m str mail.localhost
    acl jira_host hdr(host),lower,field(1,:) -m str jira.localhost
    http-request return status 404 content-type text/plain string "unknown service" if !mail_host !jira_host
    use_backend mail_host_backend if mail_host
    use_backend jira_host_backend if jira_host
backend mail_host_backend
    server mail 127.0.0.1:{mail_port}
backend jira_host_backend
    server jira 127.0.0.1:{jira_port}
""")
            subprocess.run([executable, "-c", "-f", str(config)], check=True)
            process = subprocess.Popen([executable, "-db", "-f", str(config)], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
            for _ in range(50):
                if process.poll() is not None:
                    raise RuntimeError(process.stderr.read().decode())
                try:
                    request(path_port, "/mail")
                    break
                except OSError:
                    time.sleep(0.1)
            else:
                raise RuntimeError("HAProxy 시작 시간 초과")
            checks = [
                ("경로 /mail", path_port, "/mail", "localhost", 200, "MAIL /\n"),
                ("경로 /jira/assets", path_port, "/jira/assets", "localhost", 200, "JIRA /assets\n"),
                ("유사 경로 거부", path_port, "/mailbox", "localhost", 404, "unknown service"),
                ("호스트 mail", host_port, "/login", "mail.localhost", 200, "MAIL /login\n"),
                ("호스트 jira", host_port, "/assets", "jira.localhost", 200, "JIRA /assets\n"),
                ("알 수 없는 호스트", host_port, "/", "other.localhost", 404, "unknown service"),
            ]
            for label, proxy, path, host, status, body in checks:
                actual = request(proxy, path, host)
                if actual != (status, body):
                    raise AssertionError(f"{label}: expected {(status, body)!r}, got {actual!r}")
                print(f"PASS {label}: {actual[0]} {actual[1].strip()}", flush=True)
            servers[1].shutdown()
            servers[1].server_close()
            status, _ = request(host_port, "/", "jira.localhost")
            if status != 503:
                raise AssertionError(f"중지된 Jira: expected 503, got {status}")
            print("PASS Jira 중지: 503", flush=True)
            actual = request(host_port, "/", "mail.localhost")
            if actual != (200, "MAIL /\n"):
                raise AssertionError(f"Mail 정상 유지 실패: {actual!r}")
            print("PASS Mail 정상 유지: 200 MAIL /", flush=True)
        finally:
            if process is not None:
                process.terminate()
                with contextlib.suppress(subprocess.TimeoutExpired):
                    process.wait(timeout=3)
                if process.poll() is None:
                    process.kill()
                    process.wait()
                process.stderr.close()
            for server in servers:
                server.shutdown()
                server.server_close()


if __name__ == "__main__":
    main()
