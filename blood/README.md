# Kool in Blood

This directory contains the Linux port of Kool. All 18 command groups have
Blood implementations. Building and running it requires no Go executable.
The Go application at the repository root remains the reference implementation
and the default release. The two implementations have known behavioral differences.

## Build

Install Blood 0.0.23 and Clang, then run from the repository root:

```sh
sh blood/build.sh
blood/kool --help
blood/kool run --json
sh blood/build.sh --package
```

Keep `kool` and `.assets/` together. The package contains both. The build
copies the existing presets, templates, recipes and the checked-in help,
completion scripts and agent prompts. These text files were exported from the
Go CLI and need to be kept in sync when commands change.

The executable uses installed tools: Docker Compose v2, Docker Buildx, Git
or Rift for workspaces, Mike Farah's `yq` v4 for YAML merges, curl 8.3+,
kubectl, GNU coreutils, tar and a POSIX shell. Interactive secret entry uses
Bash. The proxy uses Caddy in Docker. `proxy trust` requires sudo and
`update-ca-certificates`. `compose` and `kubectl` pass through to the local
CLIs; the latter uses your current Kubernetes context.

## Scope and limitations

- Local commands, scripts, scaffolding, workspace selection, proxy routing,
  agent installation, Cloud authentication, setup, builds, deployment,
  database access, secrets, Watch, logs, exec and tunnel sessions run in Blood.
  Unsupported input fails locally. There is no fallback to another Kool binary.
- The terminal interface, flags, dynamic completions, errors, tables and some
  JSON fields differ from Go. Script selection, multiline dotenv values, YAML
  comments, advanced Compose merges, generated Dockerfiles and Spring Initializr
  choices have limited coverage. Check generated configuration before deployment.
- Agent installation verifies checksums and refuses to overwrite changed
  skills. It uses the default skills origin. Agent detection, MCP file formatting,
  custom config directories and cleanup of obsolete files differ from Go.
- The proxy uses a Caddy container per listener and files under
  `~/.kool/proxy-blood/`. It does not import an existing Go proxy's routes.
  Stop the old proxy before switching. Concurrent config changes and rollback
  after failed starts do not have the same guarantees as the Go manager.
- Cloud credentials use `~/.kool/credentials.json`. Only the calling environment
  may select `KOOL_API_URL`. The CLI uses curl for HTTP and TLS. Kubernetes
  credentials are piped to the client for logs, interactive exec and tunnels.
  Noninteractive exec uses a private temporary file in `/dev/shm` to preserve
  stdin. A forced termination can leave that file behind.
- Cloud builds require Buildx and use inline caching. Deployment progress,
  long-build keepalives, platform selection, Watch synchronization and retry
  behavior differ from Go. Tunnels reconnect on the same loopback port but a
  failed API refresh can end the session. No production Cloud deployment,
  public registry push, system trust installation or live proxy was tested.
- `self-update` requires a GitHub release containing a `kool-blood-linux-ARCH.tar.gz`
  asset with a SHA-256 digest. It refuses a missing or mismatched package.
  No such release was published as part of this work. This build reports
  `0.0.0-dev`.

## Verification

From the repository root:

```sh
sh blood/build.sh
(cd blood && blood check && blood lint && blood test)
sh blood/smoke.sh
python3 blood/test_cloud.py
python3 blood/test_kubernetes.py
python3 blood/test_services.py
```

These tests use disposable projects. The Cloud and Kubernetes tests run real
curl and kubectl against loopback servers; the Kubernetes test needs OpenSSL.
The other tests substitute CLIs to check arguments, config files, credential
handling, disconnects and cleanup without modifying live services.

For comparisons only, build the Go reference separately:

```sh
CGO_ENABLED=0 go build -buildvcs=false -tags 'osusergo netgo static_build' \
  -ldflags '-s -w' -o blood/kool-go .
sh blood/smoke.sh
python3 blood/test_parity.py
python3 blood/benchmark.py
```

The parity suite compares script listing and help, eight scaffold workflows,
and default installs of all 19 presets. It compares YAML values and other
files byte for byte. Preset installs use a Docker stand-in. The smoke suite
also compares help and generated shell completion scripts when `kool-go` exists.

## Benchmark

Linux x86-64, Go reference `08bb135`, Blood 0.0.23, both release builds.
`benchmark.py` checks stdout equality, compiles a small C launcher and
alternates execution order. Each cell shows median wall time and median
peak RSS across 102 runs per program after six warmups. The scripts invoke
`echo hello` and real `docker compose version`. The latter includes Docker's
own startup and memory. No daemon operations or network requests are timed.

| Command | Blood | Go |
| --- | ---: | ---: |
| `--version` | 1.016 ms / 3.09 MiB | 4.611 ms / 14.14 MiB |
| `--help` | 1.152 ms / 2.99 MiB | 5.590 ms / 14.39 MiB |
| `run --json` | 1.168 ms / 3.46 MiB | 5.049 ms / 14.39 MiB |
| `run bench` | 1.574 ms / 3.43 MiB | 6.702 ms / 14.64 MiB |
| `run compose` | 51.519 ms / 27.82 MiB | 57.151 ms / 27.75 MiB |

The Blood executable was 1,739,152 bytes. Assets added 243,814 bytes for a
total of 1,982,966 bytes (1.89 MiB), versus 18,530,464 bytes (17.67 MiB)
for Go with embedded assets. Sizes exclude external tools and filesystem
allocation overhead. The compressed Blood distribution was 892,877 bytes.
These measurements cover the listed commands only.
