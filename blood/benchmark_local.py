"""Linux/Docker comparison. Only touches temporary projects and test containers."""
from concurrent.futures import ThreadPoolExecutor
import http.client
import os
from pathlib import Path
from statistics import median
import subprocess
import tempfile
import time

from test_edge import BIN, SERVER


def run(*cmd, cwd=None, env=None):
    return subprocess.check_output(cmd, cwd=cwd, env=env, text=True, timeout=90).strip()


def copies(home):
    env = dict(os.environ, HOME=str(home))
    for tool in ("reflink", "snapshot", "rift"):
        source = home / tool
        if tool == "snapshot":
            run("btrfs", "subvolume", "create", source)
        else:
            source.mkdir()
        run("git", "init", "-q", cwd=source, env=env)
        for i in range(1000):
            (source / str(i)).write_bytes(os.urandom(4096))
        (source / "large").write_bytes(os.urandom(64 * 1024**2))
        if tool == "rift":
            run("rift", "init", "--here", cwd=source, env=env)
        times = []
        for i in range(6):
            name = f"work{i}"
            cmd = ([BIN, "workspace", "create", name] if tool != "rift" else
                   ["rift", "create", "--copy-all", "--no-hooks", "--into", home / "copies", "--name", name])
            start = time.monotonic()
            copy = Path(run(*cmd, cwd=source, env=env))
            times.append(1000 * (time.monotonic() - start))
            if tool != "rift":
                assert (copy.parent / ".ids" / name).read_text().startswith("btrfs:") == (tool == "snapshot")
            if i == 1:
                print(tool, run("btrfs", "filesystem", "du", "-s", copy))
            assert (copy / "large").stat().st_size == 64 * 1024**2
            (copy / "0").write_bytes(b"changed")
            assert (source / "0").stat().st_size == 4096
            if tool == "rift":
                run("rift", "remove", "--force", "--no-hooks", copy, env=env)
            else:
                run(BIN, "workspace", "remove", name, "--force", cwd=source, env=env)
        print(tool, "median ms:", round(median(times[1:]), 2))


def proxy(home):
    name = f"bench{os.getpid()}"
    project = home / name
    project.mkdir()
    env = dict(os.environ, HOME=str(home), KOOL_GLOBAL_NETWORK=name)
    (project / "app.js").write_text(SERVER)
    (project / "compose.yaml").write_text("""
services:
  app:
    image: kooldev/node:24
    entrypoint: [node, /app.js]
    volumes: ['./app.js:/app.js:ro']
    environment: [WHO=bench]
""")
    import socket
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    (project / "kool.yml").write_text(f"""proxy:
  domain: demo.test
  routes:
    app:
      ports: ['{port}:9000']
""")
    caddy = name + "-caddy"
    config = home / "Caddyfile"
    config.write_text("http://demo.test:8080, http://*.demo.test:8080 {\n reverse_proxy app:9000\n}\n")
    try:
        run(BIN, "start", cwd=project, env=env)
        run("docker", "run", "--rm", "-d", "--name", caddy, "--network", name,
            "-p", "127.0.0.1::8080", "-v", f"{config}:/etc/caddy/Caddyfile:ro", "caddy:2.10-alpine")
        ports = {f"kool-edge-{port}": port, caddy: int(run("docker", "port", caddy, "8080/tcp").split(":")[-1])}
        rates = {key: [] for key in ports}

        def get(p):
            conn = http.client.HTTPConnection("127.0.0.1", p, timeout=5)
            conn.request("GET", "/", headers={"Host": "demo.test", "Connection": "close"})
            res = conn.getresponse()
            assert res.read() == b"bench:http:0", res.status
            conn.close()

        for p in ports.values():
            for attempt in range(30):
                try:
                    get(p)
                    break
                except (OSError, AssertionError):
                    time.sleep(.1)
        with ThreadPoolExecutor(8) as pool:
            for i in range(6):
                for key in list(ports)[::1 if i % 2 else -1]:
                    start = time.monotonic()
                    try:
                        list(pool.map(get, [ports[key]] * 500))
                    except Exception:
                        print(key, i, run("docker", "inspect", "--format", "{{.State}} {{.RestartCount}}", key))
                        subprocess.run(["docker", "logs", "--tail", "10", key])
                        raise
                    rates[key].append(500 / (time.monotonic() - start))
        for key, samples in rates.items():
            print(key, round(median(samples[1:])), "requests/s", run(
                "docker", "stats", "--no-stream", "--format", "{{.MemUsage}}", key))
    finally:
        subprocess.run(["docker", "rm", "-f", caddy])
        run(BIN, "stop", cwd=project, env=env)
        run("docker", "network", "rm", name)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(dir=BIN.parent) as tmp:
        copies(Path(tmp))
        proxy(Path(tmp))
