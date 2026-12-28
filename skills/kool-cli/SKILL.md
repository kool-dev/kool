---
name: kool-cli
description: The kool CLI - local Docker development (start/stop/restart containers, exec into services, logs, kool.yml scripts) and the kool cloud commands (deploy, logs, exec, destroy, Kool Watch monitoring on Kool Cloud). Use when running kool commands. Writing kool.cloud.yml and a production Dockerfile is the kool-cloud-deploy skill.
---

# Kool CLI

Kool simplifies Docker-based development with commands for container lifecycle, service execution, and custom scripts, and deploys the same project to Kool Cloud with `kool cloud`.

## Quick Reference

```bash
kool start                    # Start all services from docker-compose.yml
kool stop                     # Stop all services
kool restart --rebuild        # Restart and rebuild images
kool status                   # Show running containers
kool exec <service> <cmd>     # Run command in service container
kool logs -f <service>        # Follow service logs
kool run --json               # List available scripts as JSON
kool run <script>             # Run a script from kool.yml
```

## Service Lifecycle

Services are defined in `docker-compose.yml`. Kool wraps docker-compose with simpler commands.

```bash
kool start                    # Start all services
kool start app database       # Start specific services
kool start --rebuild          # Rebuild images before starting
kool start --foreground       # Run in foreground (see logs)
kool start --profile worker   # Enable a docker-compose profile

kool stop                     # Stop all services
kool stop app                 # Stop specific service
kool stop --purge             # Stop and remove volumes (destructive)

kool restart                  # Restart all services
kool restart --rebuild        # Rebuild images on restart
kool restart --purge          # Purge volumes on restart

kool status                   # Show status of all containers
```

## Executing Commands in Containers

Use `exec` to run commands inside running service containers (like SSH).

```bash
kool exec <service> <command>
kool exec app bash                      # Interactive shell
kool exec app php artisan migrate       # Run Laravel migration
kool exec app npm install               # Install npm packages
kool exec -e VAR=value app env          # With environment variable
```

## One-off Docker Containers

Use `docker` to run commands in temporary containers (not services).

```bash
kool docker <image> <command>
kool docker node npm init                           # Run npm in node container
kool docker --volume=$PWD:/app golang go build      # Mount current dir
kool docker --env=DEBUG=1 python python script.py  # With env var
kool docker --publish=3000:3000 node npm start      # Expose port
```

## Viewing Logs

```bash
kool logs                     # Last 25 lines from all services
kool logs app                 # Logs from specific service
kool logs -f                  # Follow logs (live)
kool logs -f app worker       # Follow multiple services
kool logs --tail 100          # Last 100 lines
kool logs --tail 0            # All logs
```

## Project Scripts

Scripts are defined in `kool.yml` and provide project-specific commands.

```bash
kool run --json               # List scripts as JSON [{name, comments, commands}]
kool run                      # List scripts (human-readable)
kool run <script>             # Run a script
kool run <script> -- <args>   # Pass args (single-line scripts only)
kool run -e VAR=1 <script>    # Run with environment variable
```

## Kool Cloud (`kool cloud`)

The full deploy guide (kool.cloud.yml, production Dockerfile, stack references) is the `kool-cloud-deploy` skill: https://kool.dev/skills/kool-cloud-deploy/SKILL.md. The commands:

```bash
kool cloud deploy --domain my-app.kool.cloud          # Build here, push, deploy; waits for the rollout
kool cloud deploy --domain d --json                  # JSON result on stdout; a failure is one JSON object (code, hint, docs_url, logs_url) on stderr
kool cloud logs --domain d app                       # Last 25 lines of a running service (-f, --tail 100)
kool cloud logs --domain d -c daemon0 app            # A daemon's logs (daemon0, daemon1...)
kool cloud exec --domain d app php artisan migrate   # Run a command in a running service
kool cloud destroy --domain d --yes                  # Delete the environment (destructive: ask the user first; --yes is required without a terminal)
kool cloud db list --json                            # The team's databases the token reaches (name, kind, engine, id)
kool cloud db secret db-orders --field url           # One credential of a database, on stdout (never paste it in chat)
kool cloud tunnel --database db-orders --json        # Local tunnel to a database by name or id; Ctrl-C closes it
kool cloud secret list --domain d --json              # Names of an environment's secrets, never a value
kool cloud watch status --json                       # Kool Watch: the plan, then each site's status, 30-day uptime, median, DNS, cert days
kool cloud watch enable --domain d --path /health    # Watch the environment (or `enable <url>` for any URL)
kool cloud watch disable --domain d                  # Pause it (or `disable <site id|name|url>`)
kool cloud watch config 12 --slow-ms 1500            # Change a site's checks (--path --expect --contains --not-contains --slow-ms --alert-delay --dns)
kool cloud watch incidents --open --json             # Open incidents; `incident <id>` explains one, `ack <id>` acknowledges it
kool cloud setup --yes                               # Writes kool.cloud.yml from docker-compose.yml without asking
kool cloud setup --service app --public app --port app=80 --dry-run   # Pick services/port, print instead of writing
```

- **Token:** `KOOL_API_TOKEN` from the environment or the git-ignored `.env`. A first deploy to a new domain needs a project-scoped token. Never pass `--token`, never print or ask for the token in chat.
- **Domain:** `--domain`, or `KOOL_DEPLOY_DOMAIN`. Run every command from the repo root.
- **Foreground only:** a deploy takes minutes; run it with your longest tool timeout, never in the background. Never add `--verbose` (it prints secrets).
- **Env vars** live in kool.cloud.yml: `environment:` as a map, or an env-file name (`environment: kool.deploy.env`, git-ignored, uploaded with the deploy). `"{{VAR}}"` is replaced by a variable set in the Kool panel; quote it. There is no CLI command to set plain variables. For keys and passwords, `kool cloud secret set NAME --domain d < file` sets one that nobody can read back (token permission `secrets`): ask the user to run it, never ask for the value in chat, never put it in the command.
- **Databases** are kool.cloud.yml services too: a database container with `persists:` for its data, or `cloud: true` on a MySQL service for a managed database where the cluster offers one, read with `"{{KOOL_DATABASE_HOST}}"` and the other placeholders (https://kool.dev/docs/kool-cloud/managed-databases). `kool cloud db list` lists the databases; `kool cloud tunnel --database NAME` reaches one from this machine; `kool cloud db secret NAME` reads its credentials (they are secrets: use them, never print or repeat them in chat). These need the `database` token permission; a token scoped to one environment reaches only that environment's databases.
- `logs` and `exec` reach running pods only.
- **Kool Watch** checks a site's uptime, DNS and certificate and alerts on incidents. `watch: true` (or a map of checks) at the top of kool.cloud.yml watches the environment on every successful deploy; `kool cloud watch enable` does it from the CLI. `watch` commands act on `--domain` when set, else on the team. When enabling or resuming would pass the team's Watch plan, the command fails with code `plan_limit` (HTTP 402) and an `upgrade_url`: upgrading is for a person, so stop and give them the link; never retry or pause other sites without asking. `404 watch_unavailable` means Watch is off for the team.
- **No prompts:** without a terminal (or with `--yes`, or `--json`) `kool cloud setup` never asks. It takes the flags, then defaults: every service with an image or build, `app` (or the first service with a port) public, each service's first port. `kool preset` and `kool create` take each question's default the same way; `--answer REF=value` sets one.
- **`--json`** works on every `kool cloud` command (same as `--output json`). Results go to stdout and progress to stderr. `logs` and `exec` stream raw output; only their failures are JSON.

**When a deploy fails**, the CLI prints its code: from 3.13 as `Docs:  <url>   (<code>)`, or `Code:  <code>` when there is no page, on stderr; up to 3.12 as `Error code: <code> (how to fix it: <url>)`, on stdout. With `--output json`, any version has it in the `code` and `docs_url` fields. Read the page as Markdown (`https://kool.dev/errors/<code>.md`), fix, deploy again:

| Code | Do |
|---|---|
| `config-invalid` | Fix kool.cloud.yml at the file:line printed; every error is listed at once. |
| `build-failed` | Fix the Dockerfile; reproduce with `docker build .`. |
| `registry-failed` | Deploy again (each deploy gets fresh registry credentials); if the push keeps failing, check the network and shrink the image. |
| `image-pull-failed` | Check the `image:` name and tag, or that the build pushed it. |
| `crash-loop` | The container exits: run the image locally (`docker run`), fix its start command (`CMD`). |
| `out-of-memory` | Raise `size:` on the service (`micro` is the default). |
| `not-ready` | The new pods were not ready within the deploy's 5 minutes: the app must listen on 0.0.0.0 at `expose`, soon after it starts; check the port, env vars, database. |
| `hook-failed` | A `before`/`after` command failed: run it locally, read `kool cloud logs`. |
| `unschedulable` | The cluster has no room: lower `size`/`replicas`, or ask the human. |
| `platform-timeout`, `cluster-unreachable`, `unknown-failure` | Not your code: deploy again once; if it repeats, tell the human with the logs URL. |
| `deploy-cancelled` | The deploy was interrupted; nothing changed. Deploy again in the foreground. |
| `plan_limit` (HTTP 402, `kool cloud watch`) | The team's Watch plan is full: tell the human and pass on `upgrade_url`; upgrading is for a person. |
| `cli-too-old` (HTTP 426) | Kool Cloud needs a newer kool CLI (`min_version`): ask the human to upgrade it (`curl -fsSL https://kool.dev/install \| bash`), then run the command again. |

## Global Options

All commands support:

```bash
-w, --working_dir <path>      # Run from different directory
--verbose                     # Increase output verbosity
```

## Important Rules

- **ALWAYS** run from project root (has `docker-compose.yml` and `kool.yml`) or use `-w`.
- **Service names** come from `docker-compose.yml` service definitions.
- **Script args** only work with single-line scripts; multi-line scripts reject extra args.
- **Scripts** in `kool.yml` are not full bash - use `kool docker <image> bash -c "..."` for pipes/conditionals.
