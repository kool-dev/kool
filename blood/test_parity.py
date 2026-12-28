"""Compare offline command results with the Go build. Requires mikefarah/yq v4."""

import json
import os
from pathlib import Path
import subprocess
import tempfile


BIN = Path(__file__).resolve().parent


def run(directory, binary, *args, path=None):
    return subprocess.check_output(
        [BIN / binary, *args], cwd=directory,
        env={"HOME": str(directory.parent), "PATH": path or os.environ["PATH"],
             "NO_COLOR": "1"},
        timeout=30,
    )


def files(directory):
    result = {}
    for path in directory.rglob("*"):
        if not path.is_file():
            continue
        if path.suffix == ".yml":
            data = json.loads(subprocess.check_output(["yq", "-o=json", ".", path]))
        else:
            data = path.read_bytes()
        result[path.relative_to(directory)] = data
    return result


def test_scaffolds():
    with tempfile.TemporaryDirectory() as tmp:
        for name in ["nginx", "golang-cli", "expressjs", "bunjs", "wordpress",
                     "laravel", "symfony", "nestjs"]:
            # Only use create workflows which require no image pulls or installs.
            if name in ("laravel", "symfony", "nestjs"):
                args = ["preset", name, "-y"]
            else:
                args = ["create", name, "demo", "-y"]
            results = []
            for binary in ("kool", "kool-go"):
                directory = Path(tmp) / name / binary
                directory.mkdir(parents=True)
                run(directory, binary, *args)
                results.append(files(directory))
            assert results[0] == results[1], name


def test_scripts():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / "project"
        root.mkdir()
        (root / "kool.yml").write_bytes((BIN.parent / "kool.yml").read_bytes())
        for args in [["run", "--json"], ["run", "--help"]]:
            assert run(root, "kool", *args) == run(root, "kool-go", *args), args


def test_presets():
    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp)
        docker = base / "docker"
        docker.write_text("#!/bin/sh\nexit 0\n")
        docker.chmod(0o700)
        path = tmp + os.pathsep + os.environ["PATH"]
        for preset in sorted((BIN.parent / "presets").iterdir()):
            if not preset.is_dir():
                continue
            results = []
            for binary in ("kool", "kool-go"):
                project = base / preset.name / binary
                (project / "public").mkdir(parents=True)
                run(project, binary, "preset", preset.name, "-y", path=path)
                results.append(files(project))
            assert results[0] == results[1], preset.name


if __name__ == "__main__":
    test_scripts()
    test_scaffolds()
    test_presets()
    print("Script listing, eight scaffolds and all preset comparisons passed")
