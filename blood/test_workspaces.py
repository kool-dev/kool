"""Native workspace checks, including optional Btrfs and APFS coverage."""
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


def main():
    with tempfile.TemporaryDirectory(dir=HERE) as tmp:
        root = Path(tmp).resolve()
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
