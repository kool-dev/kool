"""Offline integration test: real kubectl against a loopback HTTPS fixture."""

import json
import os
from pathlib import Path
import ssl
import subprocess
import tempfile
import threading
from test_mcp import call, data, exchange
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlsplit


class Cluster(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.headers.get("Authorization") != "Bearer test-session":
            self.send_error(401)
            return
        path = urlsplit(self.path).path
        pod = "/api/v1/namespaces/demo/pods/app"
        if path == "/api":
            data = {"kind": "APIVersions", "versions": ["v1"]}
        elif path == "/apis":
            data = {"kind": "APIGroupList", "groups": []}
        elif path == "/api/v1":
            data = {
                "kind": "APIResourceList",
                "groupVersion": "v1",
                "resources": [{"name": "pods", "kind": "Pod", "namespaced": True}],
            }
        elif path == pod:
            data = {
                "apiVersion": "v1",
                "kind": "Pod",
                "metadata": {"name": "app", "namespace": "demo"},
                "spec": {"containers": [{"name": "default"}]},
                "status": {"phase": "Running"},
            }
        elif path == pod + "/log":
            self.send_response(200)
            self.send_header("Content-Type", "text/plain")
            self.end_headers()
            self.wfile.write(b"hello from the fixture\n")
            return
        else:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(data).encode())


def test_logs():
    cli = Path(__file__).resolve().parent / "kool"
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        cert, key = root / "ca.pem", root / "key.pem"
        subprocess.run(
            ["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
             "-days", "1", "-subj", "/CN=localhost", "-addext",
             "subjectAltName=IP:127.0.0.1", "-keyout", key, "-out", cert],
            check=True, stderr=subprocess.PIPE,
        )
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(cert, key)
        with ThreadingHTTPServer(("127.0.0.1", 0), Cluster) as server:
            server.socket = tls.wrap_socket(server.socket, server_side=True)
            curl = root / "curl"
            curl.write_text("#!/bin/sh\ncat >/dev/null\nprintf '%s\\n200' \"$REPLY_JSON\"\n")
            curl.chmod(0o700)
            env = {
                "PATH": tmp + os.pathsep + os.environ["PATH"],
                "HOME": tmp,
                "KOOL_API_TOKEN": "test-api",
                "REPLY_JSON": json.dumps({
                    "server": f"https://127.0.0.1:{server.server_port}",
                    "namespace": "demo", "token": "test-session", "path": "pod/app",
                    "ca.crt": cert.read_text(),
                }),
            }
            thread = threading.Thread(target=server.serve_forever)
            thread.start()
            try:
                result = subprocess.run(
                    [cli, "cloud", "logs", "--domain", "demo.example", "app"],
                    cwd=tmp, env=env, timeout=12, capture_output=True, text=True,
                )
                assert result.returncode == 0, result.stderr
                assert result.stdout == "hello from the fixture\n", result.stdout
                _, replies = exchange(root, env, ["--cloud"], call("cloud_logs", domain="demo.example", service="app"))
                assert data(replies[0])["steps"][0]["stdout"] == result.stdout
                assert "test-session" not in str(replies)
                assert not (root / ".kube/config").exists()
            finally:
                server.shutdown()
                thread.join()


if __name__ == "__main__":
    test_logs()
    print("kubectl logs passed")
