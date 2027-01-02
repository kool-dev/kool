"""Offline process tests. All external service CLIs are temporary fixtures."""

import hashlib
import json
import os
from pathlib import Path
import select
import signal
import subprocess
import tempfile


BIN = Path(__file__).resolve().parent


def tool(path, text):
    path.write_text("#!/bin/sh\nset -eu\n" + text)
    path.chmod(0o700)


def test_services():
    with tempfile.TemporaryDirectory() as tmp:
        home = Path(tmp)
        root = home / "demo"
        root.mkdir()
        env = {"HOME": tmp, "PATH": tmp + os.pathsep + os.environ["PATH"],
               "KOOL_API_TOKEN": "test-token", "TMPDIR": tmp}

        def run(*args, ok=True):
            result = subprocess.run([BIN / "kool", *args], env=env, cwd=root,
                                    capture_output=True, timeout=15, text=True)
            assert (result.returncode == 0) == ok, (args, result.stderr)
            return result.stdout

        def asset(path, text):
            (root / path).write_text(text)
            return {"url": "https://kool.dev/" + path,
                    "sha256": hashlib.sha256(text.encode()).hexdigest()}

        rules = "<!-- kool:begin -->\nrules\n<!-- kool:end -->\n"
        index = {"schema": 1, "agents": asset("rules", rules),
                 "skills": [{"name": "kool-demo", "files": [
                     {"path": "SKILL.md", **asset("skill", "Hello\n")}]}]}
        (root / "skills.json").write_text(json.dumps(index))
        tool(home / "curl", """
case "$*" in
    *https://kool.dev/skills.json) cat skills.json; exit ;;
    *https://kool.dev/skill) cat skill; exit ;;
    *https://kool.dev/rules) cat rules; exit ;;
    *DELETE*tunnel/demo*) touch closed; echo '{}' ;;
    *tunnel/demo/refresh*) touch refreshed; cat response ;;
    *tunnel*) cat >/dev/null; cat response ;;
    *watch/sites*) echo '{"sites":[{"name":"app","id":17}]}' ;;
    *watch/incidents?limit=3\\&site=17\\&state=open) echo '{"incidents":[]}' ;;
    *) exit 4 ;;
esac
printf '\\n200'
""")
        args = ["agents", "install", "--agent", "codex", "-y"]
        run(*args, "--dry-run")
        assert not (root / ".agents").exists()
        (root / "AGENTS.md").write_text("existing\n")
        run(*args)
        run(*args)
        assert (root / "AGENTS.md").read_text() == "existing\n\n" + rules
        assert (root / ".agents/skills/kool-demo/SKILL.md").read_text() == "Hello\n"
        (root / ".cursor").symlink_to(home)
        run("agents", "install", "--agent", "cursor", ok=False)
        assert not (home / "skills").exists()
        (root / "skill").write_text("changed")
        run(*args, ok=False)
        assert json.loads(run("cloud", "watch", "incidents", "--site", "app",
                              "--limit", "3", "--open", "--json")) == {"incidents": []}

        tool(home / "docker", """
case "$*" in
    'network ls '*) echo abcd ;;
    'inspect '*) echo false ;;
    'compose up '*) cat "${COMPOSE_FILE##*:}" > override ;;
    *) echo "$*" >> docker-calls ;;
esac
""")
        (root / "docker-compose.yml").write_text("services: {app: {image: nginx}}\n")
        (root / "kool.yml").write_text(
            "proxy:\n  domain: demo.test\n  routes:\n    app:\n      ports: ['8080:80']\n")
        run("start")
        alias = "kool-ace75ef9c56acd40"
        assert alias in (root / "override").read_text()
        route = home / ".kool/edge/8080/table"
        assert route.read_text().startswith(f"http {alias} 80 ")
        assert route.read_text().endswith(" demo.test *.demo.test")
        run("stop")
        assert not route.read_text()
        (root / "kool.yml").write_text("workspaces: [app]\nscripts: {show: env}\n")
        script = root / "executable"
        tool(script, "exit 0\n")
        (root / "hardlink").hardlink_to(script)
        (root / "symlink").symlink_to("executable")
        (root / "dangling").symlink_to("absent")
        source = root
        root = Path(run("workspace", "create", "feature", "--copy").strip())
        assert (root / "hardlink").samefile(root / "executable")
        assert not script.samefile(root / "executable")
        assert (root / "symlink").readlink() == Path("executable")
        assert (root / "dangling").readlink() == Path("absent")
        assert (root / "executable").stat().st_mode == script.stat().st_mode
        assert (root / "executable").stat().st_mtime_ns == script.stat().st_mtime_ns
        assert run("-w", str(source), "workspace", "list").strip() == str(root)
        variables = dict(line.split("=", 1) for line in run("run", "show").splitlines())
        assert variables["COMPOSE_PROJECT_NAME"].startswith("demo-workspace-feature-")
        assert variables["KOOL_WORKSPACE_PROVIDER"] == "kool"
        assert not Path(variables["COMPOSE_FILE"].split(":")[-1]).exists()
        run("start", "other", ok=False)
        run("start")
        assert "dev.kool.workspace.source" in (root / "override").read_text()
        copy = root
        root = source
        run("workspace", "remove", "feature", ok=False)
        run("workspace", "remove", "feature", "--force")
        assert not copy.exists()
        run("workspace", "create", "../outside", ok=False)
        run("workspace", "create", "feature", "--copy")
        run("workspace", "create", "feature", "--copy", ok=False)
        moved = copy.with_name("renamed")
        copy.rename(moved)
        copy.symlink_to(root, target_is_directory=True)
        run("workspace", "remove", "feature", "--force", ok=False)
        assert (root / "kool.yml").exists()
        copy.unlink()
        run("workspace", "gc")
        assert moved.exists() and not run("workspace", "list").strip()

        session = {"id": "demo", "ping_interval": 2,
                   "connection": {"username": "user", "password": "private", "scheme": "redis"},
                   "kube": {"server": "https://cluster.test", "ca": "-----BEGIN CERTIFICATE-----",
                            "token": "session-token", "namespace": "ns", "pod": "app", "port": 80}}
        (root / "response").write_text(json.dumps(session))
        tool(home / "kubectl", """
test -z "${KOOL_API_TOKEN-}"
grep -q session-token < "$2"
echo 'Forwarding from 127.0.0.1:12345 -> 80'
if test ! -e first; then touch first; exit 1; fi
test "$*" = '--kubeconfig /dev/stdin port-forward --address 127.0.0.1 pod/app 12345:80'
echo ready > event
exec sleep 15
""")
        os.mkfifo(root / "event")
        fifo = os.open(root / "event", os.O_RDWR | os.O_NONBLOCK)
        proc = subprocess.Popen([BIN / "kool", "cloud", "tunnel", "--database", "db", "--json"],
                                cwd=root, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        try:
            assert select.select([fifo], [], [], 8)[0], "tunnel did not reconnect"
            proc.send_signal(signal.SIGINT)
            out, err = proc.communicate(timeout=6)
            assert proc.returncode == 0 and b"private" not in out + err, err
            assert json.loads(out)["url"] == "redis://user:****@127.0.0.1:12345"
            assert (root / "closed").exists() and (root / "refreshed").exists()
        finally:
            os.close(fifo)
            if proc.poll() is None:
                proc.kill()
                proc.wait()


if __name__ == "__main__":
    test_services()
    print("Agent, Watch, proxy, workspace and tunnel fixtures passed")
