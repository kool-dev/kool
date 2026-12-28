---
name: kool-cloud-deploy
description: Deploy an app to Kool Cloud (kool.dev) with `kool cloud deploy` - write kool.cloud.yml, a production Dockerfile and .dockerignore, deploy headless, read failures, verify with curl. Use when asked to deploy, ship, host or publish an app on Kool, Kool Cloud or a *.kool.cloud domain, or when the repo has a kool.cloud.yml. The kool commands themselves (local Docker, kool cloud logs/exec, error codes) are the kool-cli skill.
---

# Kool Cloud deploy

## Before you start (ask the human; never work around these)
- `kool` CLI installed, Docker running (`docker info`).
- `KOOL_API_TOKEN` set in the environment, or in the git-ignored `.env` that the CLI loads from the working directory. A new environment needs a **project-scoped** token. Never ask for the token in chat, never echo it, never pass `--token` (it shows in `ps` and shell history).
- A domain: `<unique-name>.kool.cloud` has HTTPS at once; a custom domain needs its DNS pointed first (the panel shows the records).

## Files: write them, or start from `kool cloud setup --yes`
With a docker-compose.yml, `kool cloud setup --yes` (kool 3.11 and later) writes a starting kool.cloud.yml from its services without asking; `--dry-run` prints it instead, and `--service`, `--public` and `--port <svc>=<port>` pick what it would default. It writes no production Dockerfile: review and complete what it wrote against the rules below. Older versions exit without a TTY, so write the files by hand:
`kool.cloud.yml` at the repo root (`kool.deploy.yml` is the legacy name), a production `Dockerfile`, a `.dockerignore`, and optionally a git-ignored env file. No docker-compose.yml is needed. Smallest valid config:
```yaml
# kool.cloud.yml
services:
  app:
    build: .        # a directory with a Dockerfile, never a Dockerfile path
    expose: 80      # integer; the port the app listens on, bound to 0.0.0.0
    public: true    # route the domain here; requires expose
```
- `build`: a directory, or `{context: ., dockerfile: Dockerfile.prod, args: {K: "v"}}`. The map form needs `context`, and `dockerfile` is relative to the repo root. `image: name:tag` instead of `build` deploys a prebuilt image.
- `public: true` on one service. A list `[{port: 80}, {port: 3000, path: /ws}]` routes a path prefix to another port, and strips the prefix.
- `environment`: a map (plain env vars) or an env-file name (stored as a Secret). `"{{VAR}}"` is replaced by the environment variable VAR set in the Kool panel. Always quote placeholders; an unknown VAR stays literal.
- `size`: `micro`, then multiples of it: `small` ×2, `medium` ×4, `large` ×8, `xlarge` ×16, `2xlarge` ×32, `3xlarge` ×48, `4xlarge` ×64. On the shared Kool Cloud cluster `micro` is 128m CPU and 256Mi RAM and is the default; a BYOC cluster or an environment can set its own base and default size, so don't promise absolute numbers there. Trials cap at `medium`, and cron and hooks default to `medium`. `replicas: N` adds pods.
- `persists: {size: 1Gi, paths: [{path: /app/data}]}` gives one disk per service. It makes every deploy stop-then-start (seconds of downtime) and pins the pods to one node. `sync: true` copies the image's copy of the path over the disk at **every pod start**: use it for skeleton folders, never for a database file. Relative paths need `root: /app`.
- `daemons: [{command: [...], size: small}]` are long-running extra containers in the same pod (queue workers), named `daemon0`, `daemon1`. If one crash-loops, the deploy fails.
- `cron: [{schedule: "*/5 * * * *", command: [...]}]` is a Kubernetes CronJob: a fresh pod per run, on the UTC clock.
- `before: [[cmd, arg]]` runs as an init container of **every new pod**. That includes the first deploy, but also every restart, reschedule and replica. If it fails, the pod never starts and the deploy fails.
- `after: [[cmd, arg]]` runs **once per deploy**, as a Job after the new pods are up. If it fails, the release rolls back.
- Hooks, daemons and cron run with the same image, env and persisted paths. Their command is passed as **arguments to the image's ENTRYPOINT**, so start your app with `CMD`, and keep any `ENTRYPOINT` one that `exec`s its arguments.
- Services reach each other by service name (`cache:6379`).
- `watch: true` (top level, next to `services`) turns on Kool Watch for the environment: uptime, DNS and certificate checks with alerts, applied by each successful deploy. A map sets the checks: `{path: /health, expect: 200 (or [200, 301]), contains: "ok", not_contains: "error", slow_ms: 1500 (100-30000), alert_delay_minutes: 2 (0-60), dns: [A, MX] (A, AAAA, CNAME, MX, NS, TXT, CAA)}`. A wrong value or unknown key stops the deploy before the build, with the line. If the environment is already watched, the block takes that site over and sets its checks; removing the block pauses the site it manages, a taken-over one included. Watch never fails a deploy: at the plan limit it prints a warning with the upgrade link; upgrading is for a person, so pass the link on and never retry around it.
- **If a docker-compose.yml exists, it is uploaded and merged under kool.cloud.yml.** Every compose service deploys unless kool.cloud.yml sets `deploy: false` on it, and compose keys you don't override (`image`, `command`, `environment`) carry over.

## Rules for every stack
- **Architecture.** Don't pass `--platform`. The CLI builds for the cluster's architecture as Kool Cloud reports it, and prints which (`Building images for linux/amd64, this cluster's architecture.`). The shared Kool Cloud runs linux/amd64. BYOC deploys go to the team's default cluster, or to the one named by `KOOL_CLOUD_CLUSTER=<slug>`, and may be arm64 (Graviton). If the CLI says Kool Cloud did not report the architecture, it builds linux/amd64: pass `--platform linux/arm64` only when the user says the nodes are arm64. A `--platform` the cluster can't run is refused before the build; older CLIs and panels accept it, and it then fails about 5 minutes later with no useful message. A comma list (`--platform linux/amd64,linux/arm64`) builds a multi-platform image and is not checked against the cluster.
- When the machine's architecture differs from the cluster's (Apple Silicon to amd64), the build runs under QEMU, which is slow, and Turbopack, Rolldown and esbuild can segfault (`qemu: uncaught target signal 11`). Build arch-independent output (JS bundles, assets) in a `FROM --platform=$BUILDPLATFORM` stage, and install native dependencies (`npm ci`, apt, pecl) in the final stage. `$BUILDPLATFORM` needs BuildKit (Docker's default builder since Docker 23).
- **Add a `.dockerignore`**: `.git`, `.env*`, the env file, `node_modules`, build output, `*.db`, and `vendor` for PHP. Without it, secrets and host binaries end up in the image.
- **Deploy** with `kool cloud deploy --domain <domain>` from the repo root, in the **foreground**, with your shell tool's longest timeout (20 minutes or more; a deploy usually takes 3 to 8 minutes, longer under QEMU). Never background it, and never end your turn while it runs. Interrupting it before `Deploy started.` cancels the deploy (kool 3.10 and later exit 130 on Ctrl-C, 143 on SIGTERM; nothing was deployed); after that line the rollout continues on the server.
- **Never use `--verbose`.** It prints the registry password and every environment variable. Never paste output that holds secrets.
- **Logs, shell, destroy:** see the `kool cloud` section of the kool-cli skill (https://kool.dev/skills/kool-cli/SKILL.md). `kool cloud exec --domain <d> <service> <cmd>` takes the command as it is (don't add `--`).
- **Verify.** `Deploy finished` means the rollout finished, not that the app works. Run `curl -sS -o /dev/null -w '%{http_code}\n' https://<domain>/`, then a real page or API call, checking its content.

## When it fails
A failed deploy prints the reason, a `Hint:` and a code: from kool 3.13 as `Docs:  <url>   (<code>)`, or `Code:  <code>` when there is no page, on stderr; from 3.10 to 3.12 as `Error code: <code> (how to fix it: <url>)`, on stdout. With `--output json` it is one object with `code`, `hint`, `docs_url` and `logs_url` (each when known). What to do for each code is the table in the kool-cli skill, and every fix page is Markdown at `https://kool.dev/errors/<code>.md`. The messages below come without a code, mostly before anything is built:

| CLI prints | Do |
|---|---|
| `could not find required file 'kool.cloud.yml'`, `no kool.cloud.yml config files found` | Run from the repo root and create the file. |
| `build entry 'X' is not a directory` | Use `build: .` or the map form. |
| `defines a build directory ('X') that does not exist` | Fix the path; it is relative to the repo root. |
| ``is public, but it does not define the `expose` entry`` | Add `expose: <port>` as an integer. |
| `yaml: ...`, `cannot unmarshal` | Fix the YAML: `expose` must be an int and `{{ }}` must be quoted. |
| `missing deploy domain` | Pass `--domain <domain>`. |
| `missing Kool.dev Cloud API token` | Ask the human to export `KOOL_API_TOKEN`. |
| `setup command is not available in non-interactive mode` (kool 3.10 and older) | Write the files yourself, or upgrade and use `kool cloud setup --yes`. |
| `426 - ...`, code `cli-too-old` | Kool Cloud needs a newer kool CLI: ask the human to upgrade it. |
| `file not found, not including on tarball: X` | Create X (the env file) first, or the deploy fails on the server. |
| `401 - Unauthenticated.` | The token is wrong or revoked: ask the human. |
| `402 - Your trial has expired...` | The human must add a payment method. |
| `the watch block of kool.cloud.yml is not valid` | Fix the `watch:` key at the file:line printed (see the watch bullet above). |
| `Kool Watch: ... is not watched` with an upgrade link | The deploy succeeded; the team's Watch plan is full. Tell the human and pass on the link; don't change the config. |
| `token > ...project-scoped token` | Ask for a project-scoped token. |
| `token > This token is scoped to environment 'X'` | Deploy to domain X. |
| `environment > Token does not have permission for this environment.` | Another team owns the domain: pick another name. |
| `deploy > Kool Cloud no longer builds images...` | Upgrade the kool CLI. |
| `building images failed: ...` with no code in any of the forms above | Read the reason after it and the build output. If a Dockerfile step failed, fix it and reproduce with `docker build .`. |
| `qemu: uncaught target signal 11`, `exec format error` during the build | Move that step into a `$BUILDPLATFORM` stage. |
| `Cannot connect to the Docker daemon` | Ask the human to start Docker. |
| `deploy failed` and nothing after it (kool 3.9 and older) | Read the reason from the API; see below. |
| `timeout waiting deploy to finish` | The CLI stopped waiting (15 minutes, or from 3.11.0 longer when Kool.dev Cloud reports a later deadline; 3.9.0 also stops on one failed status check). The deploy may still be running: check the status and curl the URL before redeploying. |
| `STUCK: the cluster stopped answering`, or `deploying (stuck ...)` before 3.11.0 | The cluster stopped answering, not the app: don't change the app. Kool keeps trying until the time shown; tell the human, and pass on the `Fix:` line if there is one. |
| `STUCK: this is on Kool's side` | Nothing to do: Kool was alerted. Wait for the outcome. |
| `no progress for ...` | The cluster answers but the app does not become ready: run the `kool cloud logs` command it shows. |
| `deploy failed: the cluster stopped answering`, `deploy failed on Kool's side.` | Not the app: don't change code. Tell the human; the deploy page says what is running once Kool checks. Redeploy once the cluster answers. |
| `500 - Server Error` from `logs` or `exec` | Nothing is running for that service yet, for example because the first deploy rolled back. |

**Reading why a deploy failed with an older CLI.** Don't use `--verbose`. Take the ID from `Logs available at: https://kool.dev/deploys/<ID>?source=cli` and run this (the `printf` keeps the token out of argv):
```bash
curl -sS -H @<(printf 'Authorization: Bearer %s\n' "$KOOL_API_TOKEN") -H 'Accept: application/json' \
  "https://kool.dev/api/deploy/<ID>/status" | jq -r '.status, .error'
```
Without `jq`, drop the pipe: the JSON is small.

**Common reasons** (whatever printed them):
- `context deadline exceeded`, or pods not ready: the new pods were not ready within 5 minutes and the deploy rolled back. A container must accept TCP on `expose` within about 40 seconds of starting. Suspects, in order:
  - a wrong-arch image;
  - the app listening on 127.0.0.1 or on another port;
  - a missing env var or database;
  - OOM at `micro` (raise `size`);
  - a crashing daemon or a failing `before` hook;
  - an `ENTRYPOINT` that ignores its arguments.

  The failed pod is gone, so reproduce locally: `docker build -t smoke . && docker run --rm -p 8080:<expose> smoke`, then `docker rmi smoke`.
- `BackoffLimitExceeded`: an `after` hook failed. Run its command locally.
- `Malformed inline YAML` near `{{`: quote the placeholder.

## Stack references (read the one that matches)
- Laravel: [references/laravel.md](references/laravel.md)
- Laravel Octane (Swoole, RoadRunner): [references/laravel-octane.md](references/laravel-octane.md), on top of the Laravel one
- Static HTML: [references/static.md](references/static.md)
- Vite/React SPA: [references/spa.md](references/spa.md)
- Next.js, with Prisma and SQLite: [references/nextjs.md](references/nextjs.md)
- Node API (Express, Nest): [references/node.md](references/node.md)
- Docs: https://kool.dev/docs/kool-cloud/kool-cloud-yml-reference. Where the docs disagree with this file, trust this file.
