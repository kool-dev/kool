<!-- kool:begin (written by kool; edits between these markers are replaced on update) -->
## Kool: local Docker and Kool Cloud deploys

**Local dev** (defined in docker-compose.yml and kool.yml):
- `kool start` / `kool stop` / `kool status`
- `kool exec <service> <cmd>`
- `kool logs -f <service>`
- `kool run <script>`; list scripts with `kool run --json`

**Deploy to Kool Cloud.** The full guide is the `kool-cloud-deploy` skill: https://kool.dev/skills/kool-cloud-deploy/SKILL.md (`kool agents install` puts it where your agent reads skills). Docs: https://kool.dev/docs/kool-cloud/kool-cloud-yml-reference

- **Files.** With a docker-compose.yml, `kool cloud setup --yes` writes kool.cloud.yml from it without asking (kool 3.11 and later; `--service`, `--public`, `--port <svc>=<port>`, `--dry-run`); review what it wrote. Otherwise, or on older versions, write them by hand.
  - `kool.cloud.yml` at the repo root, plus a production `Dockerfile` and a `.dockerignore` (`.git`, `.env*`, env files, `node_modules`, build output, `*.db`).
  - No docker-compose.yml is needed. If one exists, its services deploy too, unless kool.cloud.yml sets `deploy: false` on them.
  - Minimal config: `services: {app: {build: ., expose: <port>, public: true}}`. `build` is a directory, not a Dockerfile path. `expose` is an integer and is required by `public`. The app must listen on 0.0.0.0:<port>.
- **Output.** Add `--json` (or `--output json`) to a `kool cloud` command: the result is JSON on stdout, progress goes to stderr, and a failure is one JSON object (`error`, `code`, `hint`, `docs_url`). `cli-too-old` means upgrade the CLI.
- **Token.** It comes from `KOOL_API_TOKEN` in the environment or the git-ignored `.env`. Never pass `--token`, never print the token, never ask for it in chat.
- **Deploy.** Run `kool cloud deploy --domain <unique-name>.kool.cloud` from the repo root, in the foreground, with the longest tool timeout (20 minutes or more). Never background it, and never end the session while it runs.
- **Architecture.** Don't pass `--platform`: the CLI builds for the cluster's architecture as Kool Cloud reports it (linux/amd64 on the shared cloud), and linux/amd64 when it reports none. For a BYOC cluster, pass `--platform linux/arm64` only if the CLI says Kool Cloud did not report the architecture and the user says its nodes are arm64. When the machine's architecture differs from the cluster's (Apple Silicon to amd64), build JS/assets in a `FROM --platform=$BUILDPLATFORM` stage (needs BuildKit), because QEMU can segfault.
- **Never `--verbose`.** It prints the registry password and the environment's variables.
- **Hooks.**
  - `after` runs once per deploy, after the rollout.
  - `before` is an init container in every new pod: it runs on the first deploy, on restarts and in each replica.
  - Hook, `daemons` and `cron` commands are passed as arguments to the image ENTRYPOINT, so start the app with `CMD`.
- **Debug.**
  - `kool cloud logs --domain <d> <service>` (daemons: `-c daemon0`) and `kool cloud exec --domain <d> <service> <cmd>`.
  - With the `kool` MCP server connected (https://kool.dev/mcp, set up by `kool agents install`), its tools give an environment's status, explain a failed deploy and read deploy logs. Deploying new code is still `kool cloud deploy`.
  - On `deploy failed`, read `.error` from `GET https://kool.dev/api/deploy/<ID>/status`. The ID is in the printed `Logs available at:` URL; the skill shows a token-safe curl.
  - "Pods not ready" or `context deadline exceeded` means the new pods weren't ready within 5 minutes and the deploy rolled back. Common causes:
    - a wrong-arch image;
    - the app bound to 127.0.0.1 or to another port;
    - a missing env var or database;
    - an out-of-memory kill at the default `micro` size (set `size: small`);
    - a crashing daemon.
- **`persists`.** It gives one disk per service and makes each deploy stop-then-start. Never set `sync: true` on a database path.
- **Verify.** Curl the URL, then a real page or API call. `Deploy finished` only means the rollout finished.
- **Kool Watch** (uptime, DNS and certificate checks, with alerts). Turn it on for the environment with a top-level `watch: true` in kool.cloud.yml, or a map (`path`, `expect`, `contains`, `not_contains`, `slow_ms`, `alert_delay_minutes`, `dns`); each successful deploy applies it, and a bad block stops the deploy before the build. Or run `kool cloud watch enable --domain <d>` (or `enable <url>`). Read it with `kool cloud watch status --json` and `kool cloud watch incidents --open --json`. On `plan_limit` (HTTP 402) don't retry or work around it: upgrading the plan is for a person, so pass on the `upgrade_url`. Watch never fails a deploy.
<!-- kool:end -->
