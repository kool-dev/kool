"""Linux release comparison: rotate execution order and measure child rusage."""

import os
from pathlib import Path
from statistics import median
import subprocess
import tempfile


BIN = Path(__file__).resolve().parent
PROGRAMS = [BIN / "kool", BIN / "kool-go"]
CASES = [
    ["--version"], ["--help"], ["run", "--json"], ["run", "bench"],
    ["run", "compose"],
]


def compare(args, env):
    output = [subprocess.check_output([program, *args], env=env) for program in PROGRAMS]
    if args == ["--help"]:
        output[0] = b"".join(line for line in output[0].splitlines(True) if not line.startswith(b"  workspace "))
    if output[0] != output[1]:
        raise RuntimeError(f"Output mismatch: {args}")
    samples = [[], []]
    rows = subprocess.check_output(["./measure", *PROGRAMS, *args], env=env, text=True)
    for line in rows.splitlines():
        index, ms, kb = line.split()
        samples[int(index)].append((float(ms), int(kb) / 1024))
    results = [tuple(map(median, zip(*rows))) for rows in samples]
    print(" ".join(args), *(f"{ms:.3f} ms / {rss:.2f} MiB" for ms, rss in results),
          sep=" | ", flush=True)


if __name__ == "__main__":
    assets = sum(p.stat().st_size for p in (BIN / ".assets").rglob("*") if p.is_file())
    print("Bytes: Blood, assets, Go:", PROGRAMS[0].stat().st_size, assets, PROGRAMS[1].stat().st_size)
    print("Command | Blood median / peak RSS | Go median / peak RSS")
    with tempfile.TemporaryDirectory() as tmp:
        os.chdir(tmp)
        subprocess.run(["cc", "-O2", BIN / "measure.c", "-o", "measure"], check=True)
        env = dict(PATH=os.environ["PATH"], HOME=tmp, NO_COLOR="1")
        Path("kool.yml").write_text("scripts:\n  bench: echo hello\n  compose: docker compose version\n")
        for case in CASES:
            compare(case, env)
