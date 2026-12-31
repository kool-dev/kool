"""Exercise the Go API client with an isolated server and disposable credentials."""

import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import threading
from test_mcp import call, data, exchange, failed
from email.parser import BytesParser
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class API(BaseHTTPRequestHandler):
    def do_GET(self):
        self.path = self.path.rstrip("?")
        self.server.calls.append(self.path)
        if self.headers.get("Authorization") != "Bearer fixture":
            return self.send_error(401)
        data = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        if self.path == "/api/auth/whoami":
            reply = {"user": {"name": "Demo"}, "token": {"kind": "team"}}
        elif self.path == "/api/environments/demo.example/secrets/ONE":
            assert json.loads(data) == {"value": "private"}
            reply = {"created": True}
        elif self.path == "/api/deploy/create":
            message = BytesParser().parsebytes(self.headers.as_bytes() + data)
            fields = {p.get_param("name", header="content-disposition"): p.get_payload(decode=True)
                      for p in message.get_payload()}
            assert fields["domain"] == b"demo.example"
            with tarfile.open(fileobj=io.BytesIO(fields["deploy"])) as bundle:
                assert sorted(bundle.getnames()) == ["docker-compose.yml", "kool.cloud.yml"]
            reply = {"deploy": {"id": 4, "url": "https://demo.example", "environment": {"name": "demo"}}}
        elif self.path == "/api/deploy/start":
            assert data.startswith(b"id=4&images=")
            reply = {"status": "started"}
        elif self.path == "/api/deploy/4/status":
            reply = {"status": "success"}
        elif self.path == "/api/deploy/1000000/status":
            reply = {"status": "failed", "error": "password=never-print-this",
                     "hint": "password=never-print-this", "detail": "password=never-print-this",
                     "progress": {"step": "never-print-this"}}
        elif self.path == "/api/watch/environments/demo.example/config":
            reply = {"enabled": True}
        else:
            return self.send_error(404)
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(reply).encode())

    do_PUT = do_POST = do_GET


def test_cloud():
    with tempfile.TemporaryDirectory() as tmp, ThreadingHTTPServer(("127.0.0.1", 0), API) as api:
        api.calls = []
        root = Path(tmp)
        env = {"HOME": tmp, "TMPDIR": tmp, "PATH": os.environ["PATH"],
               "KOOL_API_URL": f"http://127.0.0.1:{api.server_port}/api"}
        (root / ".env").write_text("KOOL_DEPLOY_DOMAIN=demo.example\nKOOL_API_TOKEN=fixture\n")
        (root / "docker-compose.yml").write_text('services: {app: {image: nginx, ports: ["8080:80"]}}\n')

        def run(*args, stdin=""):
            result = subprocess.run([Path(__file__).resolve().parent / "kool", "cloud", *args, "--json"],
                                    cwd=tmp, env=env, timeout=10, capture_output=True, text=True, input=stdin)
            assert result.returncode == 0, result.stderr
            return json.loads(result.stdout)

        thread = threading.Thread(target=api.serve_forever)
        thread.start()
        try:
            assert run("whoami")["source"] == "env"
            run("login", "--with-token", stdin="fixture\n")
            env["KOOL_API_TOKEN"] = "ignored"
            assert run("whoami")["source"] == "login"
            assert run("secret", "set", "ONE", stdin="private\n")["created"]
            run("setup", "--yes")
            assert (root / "AGENTS.md").is_file()
            assert run("deploy")["deploy_id"] == 4
            assert api.calls.count("/api/deploy/create") == 1
            catalog, replies = exchange(root, env, ["--cloud", "--allow-deploy"],
                                        call("deploy", domain="demo.example"),
                                        call("deploy", domain="demo.example", confirm=True),
                                        call("deployments", id=4))
            assert "deploy" in catalog and failed(replies[0])
            assert data(replies[1])["deploy_id"] == 4
            assert data(replies[2]) == {"deploy_id": 4, "status": "success"}
            _, replies = exchange(root, env, ["--cloud"], call("deployments", id=1000000))
            assert data(replies[0]) == {"deploy_id": 1000000, "status": "failed"}
            for flags in ([], ["--output=json"]):
                result = subprocess.check_output([Path(__file__).resolve().parent / "kool", *flags,
                                                  "cloud", "deployment-status", "1000000"], cwd=root, env=env)
                assert b"failed" in result and b"never-print-this" not in result and b"progress" not in result, result
            assert api.calls.count("/api/deploy/create") == 2
            assert run("logout")["logged_out"]
        finally:
            api.shutdown()
            thread.join()


if __name__ == "__main__":
    test_cloud()
    print("Cloud authentication, secrets and deployment passed")
