# Kool in Blood

This directory contains the Linux port of Kool. All 18 command groups have
Blood implementations. Building and running it requires no Go executable.
The Go application at the repository root remains the reference implementation
and the default release. The two implementations have known behavioral differences.

## Build

Install Blood 0.0.23, Clang, GNU tar and `ldd` on glibc Linux. From the repository root:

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
for linked worktree detection, Mike Farah's `yq` v4 for YAML merges, curl 8.3+,
kubectl, GNU coreutils, tar and a POSIX shell. Interactive secret entry uses
Bash. HTTPS certificate issuance uses `openssl`. `proxy trust` requires sudo and
`update-ca-certificates`. `compose` and `kubectl` pass through to the local
CLIs; the latter uses your current Kubernetes context.

## Copy-on-write workspaces

Run from the primary project directory:

```sh
work=$(kool workspace create feature-auth)
kool workspace list
kool -w "$work" start
kool -w "$work" stop
# After saving any changes elsewhere:
kool workspace remove feature-auth --force
kool workspace gc
```

Blood walks the tree and requests a Linux `FICLONE` for each regular file
through a direct `ioctl` binding. Copies live in the sibling directory
`.PROJECT.kool-workspaces/NAME`. On filesystems without reflinks, pass `--copy`
to allow streaming file copies. Cost scales with file count. The walker
preserves ordinary permission bits, modification times, symlinks and hard
links between files in the copy. It does not preserve ownership, extended
attributes, ACLs or special permission bits, and rejects special files such
as sockets and FIFOs. `stat` still checks registry ownership and `rm
--one-file-system` handles recursive deletion.
Pause writers if a consistent point-in-time copy matters. The copy includes
ignored files, secrets, uncommitted changes and `.git`. It has independent Git
history; push or export commits before removal. Symlinks and external paths
still point wherever their targets resolve. Creation from linked Git worktrees
is refused. Existing Git worktrees remain supported. Rift metadata is ignored.

Set `workspaces: [app]` in `kool.yml` to enable isolated Compose starts.
Only listed services start, with `--no-deps`. Shared infrastructure needs
to be reachable on a shared network. An `app.test` proxy gets the workspace
host `feature-auth.workspace.app.test`. Configure local DNS separately.
Removal stops configured workspace services and discards the whole registered
directory. `gc` forgets missing copies and leaves existing directories alone.

## Local proxy

`kool start` imports the packaged listener image into local Docker on first use.
One container per loopback port uses Docker DNS, including across projects.
Blood manages exact and wildcard routes, forwarded headers and certificate
issuance. `edge/` uses `std.sys.Net`, `std.sys.Poll`, `std.sys.Dns` and
Blood's first-party `http` and `tls` packages. DNS cache entries expire
after one second or a route update. A cache miss uses the system resolver
synchronously, so a slow lookup can delay other connections. The listener
archive contains the Blood executable, glibc and the dynamic loader. Rebuild
to update bundled libraries. No Caddy or Rift installation is required.

**Development only:** Blood's TLS implementation is pre-alpha and unaudited.
It serves TLS 1.3 only. The OpenSSL CLI issues the certificates on the host;
the listener has no OpenSSL dependency. Cloud traffic still uses curl.

The private CA stays in `~/.kool/edge/`; each listener mounts only its own
directory read-only. Use `kool proxy trust` only on a development machine after
reviewing the CA and projects: trusting this CA allows it to issue certificates
for any domain. Leaf certificates last 90 days and refresh on route updates.
Rerun `kool start` to renew. The listener serves HTTP/1.1 with one request per
connection or a WebSocket upgrade. Each port uses one scheme and one certificate
covering its hosts. Limits: 512 connections, 64 KiB headers and five minutes
of inactivity. No HTTP/2, automatic HTTP redirects or public ACME certificates.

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
- Stop existing Caddy listeners before switching. Routes are separate.
  Updates use a file lock and atomic file replacements. Rollback is best effort:
  a proxy failure after Compose starts can leave services running. Stop the
  project before deleting the proxy section or changing the project name.
- Cloud credentials use `~/.kool/credentials.json`. Only the calling environment
  may select `KOOL_API_URL`. The CLI uses curl for HTTP and TLS. Kubernetes
  credentials are piped to the client for logs, interactive exec and tunnels.
  Noninteractive exec uses a private temporary file in `/dev/shm` to preserve
  stdin. A forced termination can leave that file behind.
- Cloud builds require Buildx and use inline caching. Deployment progress,
  long-build keepalives, platform selection, Watch synchronization and retry
  behavior differ from Go. Tunnels reconnect on the same loopback port but a
  failed API refresh can end the session. No production Cloud deployment,
  public registry push or system trust installation was tested.
- `self-update` requires a GitHub release containing a `kool-blood-linux-ARCH.tar.gz`
  asset with a SHA-256 digest. It refuses a missing or mismatched package.
  No such release was published as part of this work. This build reports
  `0.0.0-dev`.

## Verification

From the repository root:

```sh
sh blood/build.sh
(cd blood && blood check && blood lint && blood test)
(cd blood/edge && blood check && blood lint && blood test)
sh blood/smoke.sh
python3 blood/test_cloud.py
python3 blood/test_kubernetes.py
python3 blood/test_services.py
python3 blood/test_edge.py
```

These tests use disposable projects. The Cloud and Kubernetes tests run real
curl and kubectl against loopback servers; the Kubernetes test needs OpenSSL.
`test_edge.py` uses a real local Docker daemon and `kooldev/node:24` to check
HTTP, verified HTTPS, streaming, WebSockets, workspace routing and teardown.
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
`benchmark.py` checks stdout equality (excluding the new workspace help line), compiles a Blood launcher and
alternates execution order. Each cell shows median wall time and median
peak RSS across 102 runs per program after six warmups. The scripts invoke
`echo hello` and real `docker compose version`. The latter includes Docker's
own startup and memory. No daemon operations or network requests are timed.

| Command | Blood | Go |
| --- | ---: | ---: |
| `--version` | 1.100 ms / 3.16 MiB | 4.966 ms / 14.34 MiB |
| `--help` | 1.188 ms / 3.09 MiB | 5.518 ms / 14.46 MiB |
| `run --json` | 1.271 ms / 3.47 MiB | 5.604 ms / 14.34 MiB |
| `run bench` | 1.514 ms / 3.46 MiB | 6.771 ms / 14.59 MiB |
| `run compose` | 59.651 ms / 27.53 MiB | 66.178 ms / 27.62 MiB |

The Blood executable was 1,780,112 bytes. Assets including the compressed
listener image added 2,147,170 bytes for a total of 3,927,282 bytes (3.75 MiB),
versus 18,530,464 bytes (17.67 MiB)
for Go with embedded assets. Sizes exclude external tools and filesystem
allocation overhead and Docker's imported image. The compressed Blood
distribution was 2,817,636 bytes.

`python3 blood/benchmark_local.py` additionally needs Btrfs, `btrfs-progs`,
Rift and Docker with `kooldev/node:24` and `caddy:2.10-alpine`. On this machine:

| Local test | Kool | Reference |
| --- | ---: | ---: |
| Workspace creation | 27.39 ms | Rift 51.93 ms |
| Exclusive file data before edits | 0 B | Rift 0 B |
| Loopback HTTP requests/s | 3,217 | Caddy 2,734 |
| Container memory after load | 1.38 MiB | Caddy 17.23 MiB |

Medians of five runs after one warmup. The 67.92 MiB Git fixture contains
1,000 small files and a 64 MiB file. Rift initialization is excluded.
HTTP uses eight Python workers, 500 fresh connections per run and a shared
Node backend. Memory is one post-run `docker stats` sample per container.
These are local end-to-end measurements; client overhead and file counts
can materially affect the comparison.
