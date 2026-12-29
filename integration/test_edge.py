"""Run against a local Linux Docker daemon and the packaged listener."""
import http.client
import json
import os
from pathlib import Path
import socket
import ssl
import subprocess
import tempfile
import time
from test_mcp import call, data, exchange

BIN = Path(__file__).resolve().parent / "kool"
SERVER = """
const server = require('http').createServer((req, res) => {
  if (req.url === '/large') return res.end(Buffer.alloc(1048576, 97));
  let size = 0;
  req.on('data', data => size += data.length);
  req.on('end', () => res.end([process.env.WHO, req.headers['x-forwarded-proto'], size].join(':')));
});
server.on('upgrade', (req, socket) => {
  const key = require('crypto').createHash('sha1').update(req.headers['sec-websocket-key'] +
    '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
  socket.write('HTTP/1.1 101 Switching Protocols\\r\\nConnection: Upgrade\\r\\nUpgrade: websocket\\r\\nSec-WebSocket-Accept: ' + key + '\\r\\n\\r\\n');
  socket.once('data', data => {
    if (data.length === 8) socket.write(Buffer.from([129, 2, data[6] ^ data[2], data[7] ^ data[3]]));
  });
});
server.listen(9000, '0.0.0.0');
"""


def test_proxy():
    with tempfile.TemporaryDirectory(dir=BIN.parent) as tmp:
        home = Path(tmp)
        project = home / f"edge{os.getpid()}"
        project.mkdir()
        env = dict(os.environ, HOME=tmp, KOOL_GLOBAL_NETWORK=project.name)

        def run(*args, cwd=project):
            return subprocess.check_output([BIN, *args], cwd=cwd, env=env, text=True, timeout=45).strip()

        def request(host, body=None, sni=None, path="/"):
            if tls:
                context = ssl.create_default_context(cafile=str(home / ".kool/edge/ca.crt"))
                conn = http.client.HTTPSConnection(sni or host, port, context=context, timeout=4)
                conn._create_connection = lambda *args: socket.create_connection(("127.0.0.1", port), 4)
            else:
                conn = http.client.HTTPConnection("127.0.0.1", port, timeout=4)
            conn.request("POST", path, body, {"Host": host, "X-Forwarded-Proto": "fake"})
            res = conn.getresponse()
            result = res.status, res.read()
            conn.close()
            return result

        (project / "app.js").write_text(SERVER)
        (project / "compose.yaml").write_text("""
services:
  app:
    image: kooldev/node:24
    entrypoint: [node, /app.js]
    volumes: ['./app.js:/app.js:ro']
    environment: ['WHO=${KOOL_WORKSPACE_NAME:-source}']
""")
        try:
            for tls in (False, True):
                with socket.socket() as s:
                    s.bind(("127.0.0.1", 0))
                    port = s.getsockname()[1]
                (project / "kool.yml").write_text(f"""workspaces:
  services: [app]
  hooks:
    postcreate: '"$KOOL_EXE" start app'
proxy:
  domain: demo.test
  https: {str(tls).lower()}
  routes:
    app:
      ports: ['{port}:9000']
""")
                scheme = "https" if tls else "http"
                try:
                    if tls:
                        _, replies = exchange(project, env, ["--allow-run"],
                                              call("start", confirm=True), call("status"),
                                              call("proxy_status"), call("logs", service="app", tail=5))
                        assert data(replies[0])["exit_code"] == 0
                        assert data(replies[1])["services"][0]["running"]
                        assert data(replies[2])["routes"][0]["listener"] == "running"
                        assert data(replies[3])["exit_code"] == 0
                    else:
                        run("start")
                    for attempt in range(30):
                        try:
                            if request("demo.test")[0] == 200:
                                break
                        except OSError:
                            pass
                        time.sleep(.1)
                    assert request("other.test", sni="demo.test")[0] == 404
                    response = request("app.demo.test", b"x"*200000)
                    assert response == (200, f"source:{scheme}:200000".encode()), response
                    assert request("demo.test", iter([b"123", b"45"])) == (200, f"source:{scheme}:5".encode())
                    assert request("demo.test", path="/large") == (200, b"a" * 1048576)
                    with socket.create_connection(("127.0.0.1", port), 4) as raw:
                        sock = raw
                        if tls:
                            ctx = ssl.create_default_context(cafile=str(home / ".kool/edge/ca.crt"))
                            sock = ctx.wrap_socket(raw, server_hostname="demo.test")
                        with sock:
                            sock.sendall(b"GET / HTTP/1.1\r\nHost: demo.test\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"
                                         b"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
                            assert b"s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" in sock.recv(1024)
                            sock.sendall(b"\x81\x82\x01\x02\x03\x04Ik")
                            assert sock.recv(4) == b"\x81\x02Hi"
                    env["COMPOSE_PROJECT_NAME"] = project.name + "-custom"
                    copy = Path(run("workspace", "create", "feature", "--copy"))
                    del env["COMPOSE_PROJECT_NAME"]
                    try:
                        (copy / "app.js").write_text(SERVER + "// changed")
                        assert (project / "app.js").read_text() == SERVER
                        for attempt in range(30):
                            if request("feature.workspace.demo.test")[0] == 200:
                                break
                            time.sleep(.1)
                        assert request("feature.workspace.demo.test") == (200, f"feature:{scheme}:0".encode())
                    finally:
                        if tls:
                            (copy / "kool.yml").unlink()
                        else:
                            (copy / "kool.yml").write_text("workspaces: {services: []}")
                        if tls:
                            _, replies = exchange(project, env, ["--allow-workspaces"],
                                                  call("worktree_remove", name="feature", confirm=True))
                            assert data(replies[0])["removed"] == "feature"
                        else:
                            run("workspace", "remove", "feature", "--force")
                    assert request("demo.test")[0] == 200
                    assert request("feature.workspace.demo.test", sni="demo.test")[0] == 404
                except Exception:
                    for route in json.loads((home / f".kool/edge/{port}/table").read_text() or "[]"):
                        print(route["Hosts"], route["Address"])
                    subprocess.run(["docker", "compose", "logs", "--tail", "10"], cwd=project, env=env)
                    subprocess.run(["docker", "logs", "--tail", "10", f"kool-edge-{port}"])
                    raise
                finally:
                    run("stop")
                assert not (home / f".kool/edge/{port}/table").read_text()
        finally:
            subprocess.run(["docker", "network", "rm", project.name])


if __name__ == "__main__":
    test_proxy()
