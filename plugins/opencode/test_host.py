"""Exercise OpenCode's real inventory and strategy dispatch in a disposable HOME."""
import json
import os
from pathlib import Path
import subprocess
import tempfile

plugin = Path(__file__).resolve().parent
exe = plugin.parents[1] / "integration" / ("kool.exe" if os.name == "nt" else "kool")

with tempfile.TemporaryDirectory(dir=plugin) as temp:
    home = Path(temp)
    project = home / "sample project"
    project.mkdir()
    env = dict(os.environ, HOME=temp, TMPDIR=temp)
    for key in ("DATA", "STATE", "CONFIG", "CACHE"):
        env[f"XDG_{key}_HOME"] = str(home / key)
    for key in list(env):
        if key.startswith("OPENCODE_"):
            del env[key]

    def run(*args):
        return subprocess.check_output(args, cwd=project, env=env, text=True, timeout=60)

    run("git", "init", "-q")
    run("git", "-c", "user.name=Test", "-c", "user.email=test@example.org",
        "commit", "-qm", "Initial", "--allow-empty")
    package = os.environ.get("KOOL_TEST_PLUGIN", str(plugin))
    config = {"plugins": [{"package": package, "options": {"executable": str(exe), "allowCopy": True}}]}
    (project / "opencode.json").write_text(json.dumps(config))

    def api(operation, *args):
        raw = run("opencode", "api", "--standalone", operation, *args)
        return json.loads(raw) if raw.strip() else None

    project_id = api("location.get")["project"]["id"]

    def call(operation, **args):
        return api("worktree." + operation, "--data", json.dumps({"projectID": project_id, **args}))

    def inventory():
        return [entry["directory"] for entry in api("worktree.list", "--param", f"projectID={project_id}")
                if entry.get("strategy") == "kool"]

    first = call("create", name="first")["directory"]
    assert inventory() == [first]
    (Path(first) / "uncommitted").write_text("from first")
    second = call("create", name="second", **{"from": first})["directory"]
    assert (Path(second) / "uncommitted").read_text() == "from first"
    run(exe, "workspace", "create", "external", "--copy")
    call("refresh")
    assert {Path(p).name for p in inventory()} == {"external", "first", "second"}
    for directory in inventory():
        call("remove", directory=directory, force=True)
        assert not Path(directory).exists()
    assert not inventory()
    print("OpenCode worktree create, fork, refresh and removal passed")
