"""Native workspace checks, including optional Btrfs and APFS coverage."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
BIN = HERE / ("kool.exe" if os.name == "nt" else "kool")


def run(project, *args, ok=True):
    result = subprocess.run([BIN, *args], cwd=project, text=True, capture_output=True, timeout=30)
    assert (result.returncode == 0) == ok, (args, result.stdout, result.stderr)
    return result.stdout.strip()


def verify(project, strict=False):
    data = project / "ignored file"
    data.write_bytes(os.urandom(127 * 1024 + 13))
    (project / ".gitignore").write_text("ignored file\n")
    (project / "nested").mkdir(exist_ok=True)
    (project / "nested/file").write_text("retained")
    (project / "empty").touch()
    run(project, "workspace", "create", "../escape", ok=False)
    if os.name == "nt":
        run(project, "workspace", "create", "CON.txt", ok=False)
    options = [] if strict else ["--copy"]
    clone = Path(run(project.parent, "-w", str(project), "workspace", "create", "topic", *options))
    assert Path(run(project, "workspace", "list")).samefile(clone)
    assert (clone / "ignored file").read_bytes() == data.read_bytes()
    assert (clone / "nested/file").read_text() == "retained"
    assert (clone / "empty").stat().st_size == 0
    if (project / ".git").exists():
        assert (clone / "tracked").read_text() == "uncommitted"
        subprocess.run(["git", "add", "tracked"], cwd=clone, check=True)
        assert subprocess.check_output(["git", "show", ":tracked"], cwd=project) == b"original"
        assert subprocess.check_output(["git", "show", ":tracked"], cwd=clone) == b"uncommitted"
    (clone / "ignored file").write_bytes(b"changed")
    assert data.stat().st_size > 1024
    # Exercise the native child-process and Compose paths without Docker.
    (clone / "probe.py").write_text(
        "import os, pathlib\n"
        "assert os.environ['KOOL_WORKSPACE_PROVIDER'] == 'kool'\n"
        "assert os.environ['COMPOSE_PROJECT_NAME'].startswith('sample-workspace-topic-')\n"
        "assert os.environ['KOOL_PROXY_HOST'] == 'topic.workspace.demo.test'\n"
        "files = os.environ['COMPOSE_FILE'].split(os.pathsep)\n"
        "assert len(files) == 2 and all(pathlib.Path(p).is_file() for p in files)\n"
        "print(files[-1])\n")
    (clone / "compose.yaml").write_text("name: sample\nservices: {app: {image: nginx}}\n")
    config = clone / "kool.yml"
    config.write_text("workspaces: [app]\nproxy: {domain: demo.test}\nscripts: {probe: 'python probe.py'}\n")
    override = run(clone, "run", "probe")
    assert override and not Path(override).exists()
    config.unlink()
    run(project, "workspace", "create", "topic", ok=False)
    run(project, "workspace", "remove", "topic", ok=False)
    assert clone.exists()
    snapshot = (clone.parent / ".ids/topic").read_text().startswith("btrfs:")
    run(project, "workspace", "remove", "topic", "--force")
    assert not clone.exists() and not run(project, "workspace", "list")
    run(project, "workspace", "gc")
    return snapshot


def hooks(project):
    project.mkdir()
    config = project / "kool.yml"
    trace = project / "trace"
    (project / "hook.py").write_text("""
import json, os, subprocess, sys
from pathlib import Path
event = os.environ["KOOL_HOOK_EVENT"]
source = Path(os.environ["KOOL_HOOK_SOURCE"])
target = Path(os.environ["KOOL_HOOK_WORKSPACE"])
assert target.name == os.environ["KOOL_HOOK_NAME"] == 'topic'
inside = event in ('postcreate', 'preremove')
assert Path.cwd().samefile(target if inside else source)
assert target.exists() == inside
exe = os.environ["KOOL_EXE"]
paths = json.loads(subprocess.check_output([exe, "workspace", "list", "--output=json"], timeout=5))
assert bool(paths) == inside
if event == 'postcreate':
    assert Path('trace').read_text() == 'precreate '
    result = subprocess.run([exe, 'workspace', 'create', 'nested'], capture_output=True, timeout=5)
    assert result.returncode != 0
with (source / 'trace').open('a') as f:
    f.write(event + ' ')
print('hook diagnostic')
""")
    config.write_text("""workspaces:
  services: []
  hooks:
    - precreate: python hook.py
    - postcreate:
        - run: python hook.py
        - python hook.py
    - preremove: python hook.py
    - postremove: python hook.py
""")
    create = ["workspace", "create", "topic", "--copy", "--output=json"]
    remove = ["workspace", "remove", "topic", "--force"]
    copy = Path(json.loads(run(project, *create)))
    (copy / "kool.yml").write_text("workspaces: {hooks: {preremove: 'exit 1'}}")
    run(project, "workspace", "remove", "topic", ok=False)
    run(project, *remove)
    assert trace.read_text() == 'precreate postcreate postcreate preremove postremove '
    config.write_text("workspaces: {hooks: {precreate: 'exit 1'}}")
    run(project, *create, ok=False)
    assert not copy.exists()
    config.write_text("workspaces: {hooks: {postcreate: 'exit 1'}}")
    run(project, *create, ok=False)
    assert Path(run(project, "workspace", "list")).samefile(copy)
    config.write_text("workspaces: {hooks: {preremove: 'exit 1'}}")
    run(project, *remove, ok=False)
    assert copy.exists()
    config.write_text("workspaces: {hooks: {postremove: 'exit 1'}}")
    run(project, *remove, ok=False)
    assert not copy.exists() and not run(project, "workspace", "list")
    config.write_text("workspaces: {hooks: {precreate: 'exit 1', preremove: 'exit 1'}}")
    run(project, *create, "--no-hooks")
    run(project, *remove, "--no-hooks")
    command = '"%KOOL_EXE%" workspace list' if os.name == "nt" else '"$KOOL_EXE" workspace list'
    config.write_text(f"workspaces:\n  hooks:\n    postcreate: '{command}'\n")
    run(project, *create)
    run(project, *remove)
    config.write_text("hooks: {precreate: 'exit 1', preremove: 'exit 1'}")
    run(project, *create)
    run(project, *remove)
    (project / "compose.yaml").write_text("services: {app: {image: nginx}}\n")
    (project / "env.py").write_text("""import os
from pathlib import Path
assert os.environ["COMPOSE_PROJECT_NAME"].startswith("custom-workspace-feature_a-")
assert os.environ["KOOL_PROXY_HOST"].startswith("feature-a-")
files = os.environ["COMPOSE_FILE"].split(os.pathsep)
assert len(files) == 2 and Path(files[0]).parent.samefile(Path.cwd())
Path("passed").touch()
""")
    config.write_text(f"""workspaces:
  services: [app]
  hooks:
    postcreate: '{command.replace("workspace list", "run probe")}'
proxy: {{domain: demo.test}}
scripts:
  probe: python env.py
  fork: kool workspace create feature_a --copy
""")
    run(project, *create, "--no-hooks")
    subprocess.run([BIN, "run", "fork"], cwd=copy, env=dict(os.environ, COMPOSE_PROJECT_NAME="custom"),
                   check=True, timeout=20)
    assert (copy.parent / "feature_a/passed").is_file()
    run(project, "workspace", "remove", "feature_a", "--force")
    run(project, *remove)


def main():
    with tempfile.TemporaryDirectory(dir=HERE) as tmp:
        root = Path(tmp).resolve()
        hooks(root / "hook project")
        project = root / "ordinary project"
        project.mkdir()
        subprocess.run(["git", "init", "-q"], cwd=project, check=True)
        (project / "tracked").write_text("original")
        subprocess.run(["git", "add", "tracked"], cwd=project, check=True)
        (project / "tracked").write_text("uncommitted")
        assert "workspace create" in run(project, "workspace", "--help")
        assert not verify(project, strict=sys.platform == "darwin")
        if sys.platform == "linux" and shutil.which("btrfs"):
            sub = root / "subvolume"
            if subprocess.run(["btrfs", "subvolume", "create", sub], capture_output=True).returncode == 0:
                assert verify(sub, strict=True)
                (sub / "nested/file").unlink()
                (sub / "nested").rmdir()
                subprocess.run(["btrfs", "subvolume", "create", sub / "nested"], check=True)
                assert not verify(sub, strict=True)
                print("Btrfs snapshot and nested-subvolume fallback passed")
    print("Workspace checks passed on", sys.platform)


if __name__ == "__main__":
    main()
