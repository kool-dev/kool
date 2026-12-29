"""Exercise the packaged server over stdio, without a daemon or external APIs."""
import json
import os
from pathlib import Path
import subprocess
import tempfile

HERE = Path(__file__).resolve().parent
KOOL = HERE / ("kool.exe" if os.name == "nt" else "kool")


def call(name, /, **arguments):
    return {"method": "tools/call", "params": {"name": name, "arguments": arguments}}


def exchange(root, env, flags, *requests):
    initialize = {"method": "initialize", "params": {
        "protocolVersion": "2025-11-25", "capabilities": {},
        "clientInfo": {"name": "kool-test", "version": "1"},
    }}
    messages = [initialize, {"method": "notifications/initialized"}, {"method": "tools/list"},
                *requests, {"method": "ping"}]
    for i, msg in enumerate(messages):
        msg["jsonrpc"] = "2.0"
        if i != 1:
            msg["id"] = i
    replies = []
    with subprocess.Popen([KOOL, "mcp", *flags], cwd=root, env=env, stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, text=True, encoding="utf8") as server:
        for msg in messages:
            server.stdin.write(json.dumps(msg) + "\n")
            server.stdin.flush()
            if "id" in msg:
                replies.append(json.loads(server.stdout.readline()))
        server.stdin.close()
        assert server.wait(timeout=10) == 0
    assert [r["id"] for r in replies] == [m["id"] for m in messages if "id" in m], replies
    assert replies[0]["result"]["serverInfo"]["name"] == "kool"
    assert replies[-1]["result"] == {}
    catalog = {t["name"]: t for t in replies[1]["result"]["tools"]}
    return catalog, replies[2:-1]


def data(reply):
    result = reply["result"]
    assert not result.get("isError"), result
    assert json.loads(result["content"][0]["text"]) == result["structuredContent"]
    return result["structuredContent"]


def failed(reply):
    return "error" in reply or reply["result"].get("isError", False)


def test_mcp():
    with tempfile.TemporaryDirectory(dir=HERE) as tmp:
        home = Path(tmp).resolve()
        root = home / "test project"
        root.mkdir()
        env = dict(os.environ, HOME=str(home), KOOL_API_TOKEN="never-print-this")
        (root / "kool.yml").write_text("scripts:\n  test:unit: ['python probe.py', 'python probe.py']\n  broken: python fail.py\n"
                                      "proxy:\n  domain: demo.test\n  routes: {app: {ports: ['8080:80']}}\n")
        (root / "probe.py").write_text("import sys\nassert not sys.stdin.read()\nprint('hello')\nprint('note', file=sys.stderr)\n")
        (root / "fail.py").write_text("raise SystemExit(42)\n")
        catalog, replies = exchange(root, env, [], call("project_info"), call("guide", topic="list"),
                                    call("preset_list"), call("recipe_list"), call("script_list"),
                                    call("proxy_list"), call("worktree_list"), call("logs", tail=0),
                                    call("status", unexpected=True), call("script_run", name="test:unit", confirm=True),
                                    call("worktree_remove", name="abc", confirm=True), call("deploy", domain="demo.test"))
        assert len(catalog) == 10 and all(t["annotations"]["readOnlyHint"] for t in catalog.values())
        assert "never-print-this" not in str(replies)
        assert Path(data(replies[0])["directory"]).samefile(root)
        assert "mcp" in [t["id"] for t in data(replies[1])["topics"]]
        assert "laravel" in data(replies[2])["presets"]
        assert "npm" in data(replies[3])["recipes"]
        assert data(replies[4])["scripts"] == ["broken", "test:unit"]
        assert data(replies[5])["routes"][0]["hosts"] == ["demo.test", "*.demo.test"]
        assert data(replies[6]) == {"workspaces": []}
        assert all(failed(r) for r in replies[7:])
        assert not (home / ".test project.kool-workspaces").exists()
        (home / "kool").mkdir()
        (home / "kool/kool.yml").write_text("scripts: {test:unit: 'exit 1'}")
        catalog, replies = exchange(root, env, ["--allow-run", "--allow-workspaces", "--cloud"],
                                    call("script_run", name="test:unit", confirm=True),
                                    call("script_run", name="broken", confirm=True),
                                    call("script_run", name="test:unit", confirm="true"),
                                    call("worktree_create", name="../escape", confirm=True),
                                    call("worktree_create", name="demo", confirm=True, allow_copy=True),
                                    call("worktree_remove", name="demo", confirm=False), call("worktree_list"),
                                    call("worktree_remove", name="demo", confirm=True), call("worktree_list"))
        assert len(catalog) == 18
        assert "deployments" in catalog and "deploy" not in catalog
        step = data(replies[0])["steps"][0]
        assert data(replies[0])["steps"] == [step, step]
        assert step["stdout"].strip() == "hello" and step["stderr"].strip() == "note"
        assert all(failed(r) for r in replies[1:4]) and "42" in str(replies[1])
        directory = data(replies[4])["directory"]
        assert failed(replies[5]) and data(replies[6])["workspaces"] == [directory]
        assert data(replies[7]) == {"removed": "demo"} and not data(replies[8])["workspaces"]
        assert not Path(directory).exists()
        (root / "kool.yml").unlink()
        (root / "compose.yaml").write_text("name: explicit-name\nservices: {}\n")
        _, info = exchange(root, env, [], call("project_info"))
        assert data(info[0])["compose_project"] == "explicit-name"
        (root / "kool.yml").write_text("workspaces: {hooks: {precreate: 'exit 1', preremove: 'exit 1'}}")
        create = call("worktree_create", name="demo", confirm=True, allow_copy=True)
        remove = call("worktree_remove", name="demo", confirm=True)
        _, replies = exchange(root, env, ["--allow-workspaces"], create, remove)
        assert data(replies[0])["directory"] == directory and data(replies[1])["removed"] == "demo"
        _, replies = exchange(root, env, ["--allow-workspaces", "--allow-run"], create)
        assert failed(replies[0]) and not Path(directory).exists()
        skill = subprocess.check_output([KOOL, "skill"], cwd=root)
        subprocess.run([KOOL, "skill", "install"], cwd=root, check=True)
        installed = root / ".agents/skills/kool-mcp/SKILL.md"
        assert installed.read_bytes() == skill
        installed.write_text("local")
        assert subprocess.run([KOOL, "skill", "install"], cwd=root, capture_output=True).returncode != 0
        assert installed.read_text() == "local"


if __name__ == "__main__":
    test_mcp()
    print("MCP catalog, scope, script I/O, workspaces, guides and skill passed")
