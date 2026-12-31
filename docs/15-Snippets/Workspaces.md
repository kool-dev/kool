# Workspaces and local proxy

Kool runs selected services in separate Compose projects for Kool copies, [Git worktrees](https://git-scm.com/docs/git-worktree) and [Rift](https://github.com/anomalyco/rift) workspaces. You choose which services to isolate and which to share.

## Independent copies

From the root of a checkout, run `kool workspace create task-a`. The command prints
the new directory. It includes ignored files, secrets, local commits and pending
edits. Each copy has its own Git index. A copy made from another copy is a sibling.
Symlinks can still point outside the checkout.

Kool tries writable Btrfs snapshots for subvolume roots without nested subvolumes,
Linux reflinks, APFS cloning or ReFS block cloning. `--copy` permits full copies
when cloning fails (for example, NTFS). Pause writes during file-by-file copies.
Use `kool workspace list --output json` for registered paths, and `kool workspace
gc` to clear registrations for missing directories.

Configure `workspaces` below before starting services. Export any commits and
leave the copy before running `kool workspace remove task-a --force` from the
source. Kool records Compose projects started with `kool start` outside the
copy so removal can stop them even after `kool.yml` changes. If cleanup fails,
the copy stays registered. Removal permanently discards the copy.

File-based Unix copies skip socket endpoints and require extended attributes
on the destination directory for identity checks. Preserve the
`user.kool.workspace` attribute. A workspace name that needs normalization
for DNS gets a short hash suffix. Check the hostname with `kool status`.

## Kool workspace hooks

Use `workspaces: [app, node]` for services alone. To add lifecycle commands,
expand `workspaces` in `kool.yml` or `kool.yaml`:

```yaml
workspaces:
  services: [app, node]
  hooks:
    precreate: git status --short
    postcreate:
      - run: kool start app
      - kool status
    preremove: git status --short
    postremove: echo "Workspace removed"
```

Omit `services` or use `services: []` for hooks without Compose isolation.
Each phase accepts a shell command or a list of commands. Steps can be strings
or `run` entries. `hooks` also accepts a list of phase mappings, such as
`[{postcreate: kool start}, {postcreate: kool status}]`. Repeated steps for
one phase run in declaration order. Only `workspaces.hooks` triggers commands.

| Phase | Working directory | Timing |
| --- | --- | --- |
| `precreate` | Checkout being copied | Before copying. Changes here are included. |
| `postcreate` | New copy | After registration, so `kool start` targets the copy. |
| `preremove` | Copy being removed | After `--force` and identity checks, before the automatic stop. |
| `postremove` | Original project | After deletion and deregistration. |

Kool reads both phases from the checkout where you initiate the operation.
For removal this is always the original project. Each step runs separately
with `/bin/sh -ec` on Unix or `cmd.exe /c` on Windows. Output goes to stderr
so stdout remains usable for paths and JSON. Hooks receive `KOOL_HOOK_EVENT`,
`KOOL_HOOK_NAME`, `KOOL_HOOK_SOURCE` (initiating checkout),
`KOOL_HOOK_WORKSPACE` (absolute copy path), and `KOOL_EXE` (CLI path).
`kool workspace list` is safe inside hooks. Nested mutations of the same
registry are rejected. Listing and `gc` never trigger hooks.

A nonzero exit stops the sequence. A failed pre-hook cancels the operation.
A failed `postcreate` leaves the copy registered for inspection. A failed
`postremove` reports the error after deletion. Earlier shell effects remain.

Hooks execute with your host permissions. Review them first or pass
`--no-hooks` to `create` or `remove`. The flag keeps the automatic stop and
registration checks. MCP requires both `--allow-workspaces` and `--allow-run`
to execute hooks. OpenCode needs `allowHooks: true` in the plugin options.

For example, each workspace can run its own app and Vite server using shared PostgreSQL and Redis. Independent data requires a workspace-local database with separate connections and storage.

## Runnable Node + Vite example

Try [kool-worktree-example](https://github.com/kool-dev/kool-worktree-example): Node + Vite HMR, shared PostgreSQL/Redis, Rift hooks, tests, and an optional private database.

The example needs Docker Engine 28+, Compose 2.24.4+ (`!reset` / `!override`), and a Kool build with workspace/proxy support. Until released, follow its README to build the feature branch.

```bash
git clone https://github.com/kool-dev/kool-worktree-example.git
cd kool-worktree-example
kool start
# Wait for the app and Vite to be ready, then open http://demo.localhost.

git worktree add ../task-a -b task-a
cd ../task-a
kool start
# Open http://task-a.workspace.demo.localhost once services are ready.
kool run test
kool status
```

Edit `src/main.js` in `task-a` to see HMR there. Both apps see the shared database counter. Tests run in the current app container; use separate data for destructive integration tests.

Stop before removing a plain Git worktree:

```bash
kool stop
cd ../kool-worktree-example
git worktree remove ../task-a
```

Save or commit edits before removal. Hostnames follow workspace directory names, with a suffix for duplicate Git worktree basenames. Check project names with `kool status`.

## Rift lifecycle hooks

Start the original project first. This `.rift.toml` starts each Rift workspace after creation and stops it before removal:

```toml
version = 1

[[hooks.postcreate]]
run = "kool start"

[[hooks.preremove]]
run = "kool stop"
```

Use the same Kool commands inside Rift workspaces. Plain Git worktrees do not run these hooks.

## Configuration

Configure workspace services and proxy routes once in `kool.yml`:

```yaml
workspaces:
  - app
  - node

proxy:
  domain: "${APP_DOMAIN:-app.localhost}"
  routes:
    app:
      ports: ["80:80"]
      hosts: ["@", "*"]
    node:
      ports:
        - "3001:3001"

scripts:
  # Existing scripts remain here.
```

Both features are opt-in: a non-empty service list in `workspaces` or `workspaces.services` enables Compose isolation; `proxy` enables managed routes.

A port uses `listen:target`:

```text
"80:8080"
 host port : service container port
```

Each port applies to every host in its route:

```text
@                  proxy.domain
*                  wildcard before proxy.domain
api                api.proxy.domain
admin.example.test complete hostname
```

`hosts` defaults to `["@", "*"]` (base domain and wildcard). Use `["@"]` for the base domain alone.

In a workspace, `api` becomes `api.<workspace>.workspace.<domain>`. Complete hostnames stay unchanged.

`proxy.network` defaults to `KOOL_GLOBAL_NETWORK`, or `kool_global`.

Kool sets `KOOL_PROXY_DOMAIN` and the current context's `KOOL_PROXY_HOST` before Compose starts. Pass them to your app or Vite:

```yaml
environment:
  VITE_PUBLIC_ORIGIN: "http://${KOOL_PROXY_HOST}:3001"
```

No Kool or proxy labels are required in `docker-compose.yml`.

### Debugging internal proxy aliases

Kool gives every proxied service a stable, 21-character Docker network alias:
`kool-` followed by a hash of the full Compose project and service names. This
keeps upstream DNS names short even for long workspace or service names. Browser
hostnames and Compose service names are unchanged.

Run `kool proxy aliases` in the source project or workspace to see its configured
project, service, network, and alias mappings. The command does not require Docker
or the listener and shows intended configuration, not live container state.

When upgrading from project/service-based aliases, recreate all proxied services
with `kool start` in each project/workspace so Docker and Kool use the new names
together.

### Vite assets and HMR

Configure Vite to use the public origin passed by Compose:

```js
import { defineConfig } from 'vite';

const origin = new URL(process.env.VITE_PUBLIC_ORIGIN);

export default defineConfig({
  server: {
    host: '0.0.0.0',
    port: 3001,
    strictPort: true,
    origin: origin.origin,
    allowedHosts: [origin.hostname],
    // App HTML is served on the default HTTP/HTTPS port in this setup.
    cors: { origin: `${origin.protocol}//${origin.hostname}` },
    hmr: {
      host: origin.hostname,
      protocol: origin.protocol === 'https:' ? 'wss' : 'ws',
      clientPort: Number(origin.port || (origin.protocol === 'https:' ? 443 : 80)),
    },
  },
});
```

Apps generating HTML must also use `VITE_PUBLIC_ORIGIN` for `/@vite/client` and application modules. Configure framework plugins' equivalent asset URL. Adjust CORS for non-default app ports. Kool forwards WebSocket upgrades; HTTPS requires `wss` and a trusted local CA.

## Compose services

Mount the current directory and join the external shared network:

```yaml
services:
  app:
    image: example/app
    volumes:
      - .:/app:delegated
    networks:
      - kool_global

  node:
    image: node:22
    working_dir: /app
    volumes:
      - .:/app:delegated
    networks:
      - kool_global

  database:
    image: mysql:8
    networks:
      - kool_global

networks:
  kool_global:
    external: true
    name: "${KOOL_GLOBAL_NETWORK:-kool_global}"
```

Kool owns published proxy ports, removes them from proxied services and clears fixed workspace `container_name` values.

Workspace starts use `--no-deps`. Start shared infrastructure in the original project first; `depends_on` will not start unselected services or wait for them. Prepare each workspace's dependencies/environment files and retry connections until services are ready.

Use project-specific shared aliases such as `demo-database`; generic names can collide across projects. Include code-dependent queue workers in `workspaces` as needed. Sharing Redis does not isolate worker code or jobs.

### Choosing separate data

Add a database to `workspaces` for independent data. Point the app at it over a project-local network or unique alias, and use project-scoped storage. Reusing the source connection string or a fixed external volume still shares data. Kool does not rewrite connections or clone data; the example includes a Compose override for this setup.

## Managed proxy

Kool runs one Go listener per port in a read-only Docker container named
`kool-edge-PORT`. It binds to loopback, joins the configured Docker networks
and supports streaming and WebSocket upgrades. It has no admin API or Docker
socket. `kool start` publishes a route table atomically under
`~/.kool/edge/PORT/`. `kool stop` removes the project's routes and removes
unused listeners. `kool proxy aliases` shows each service's Docker DNS name.

When upgrading, stop projects using the previous proxy with
`KOOL_PROXY_DRIVER=caddy kool stop` before starting them with the new default.
The legacy driver remains available via that environment variable. The two
drivers cannot publish the same port. Reinstall local trust for the new CA.

With `domain: app.localhost`:

```text
Source:
app.localhost             -> app
*.app.localhost           -> app

Workspace task-a:
task-a.workspace.app.localhost   -> task-a app
*.task-a.workspace.app.localhost -> task-a app
```

One hostname can route to the app on `80:80` and Vite on `3001:3001`.

All routes on the same port must agree on HTTP or HTTPS.

## Local HTTPS

Enable the local certificate authority with `proxy.https`:

```yaml
proxy:
  domain: "${APP_DOMAIN:-app.localhost}"
  https: true
  routes:
    app:
      ports: ["443:80"]
    node:
      ports: ["3001:3001"]
      hosts: ["@"]
```

This enables TLS 1.3 on each listener. Kool issues three-month certificates
on start. Restart to renew. The CA is `~/.kool/edge/ca.crt`; keep its private
key on the host and protect the entire directory.

Trust the local CA on macOS, Linux or Windows:

```bash
kool start
kool proxy trust
```

Trust installation needs administrator privileges on macOS and Linux. Windows uses the current user's store. On WSL it updates Linux only; import the CA into Windows for Windows browsers.

HTTPS does not add HTTP redirects. Configure the TLS ports clients should use.

## Commands

Start runs the full original project or the selected workspace services. Workspace project names include a canonical-path hash, such as `example-workspace-task-a-<path-hash>`; avoid hardcoding container names.

Use existing commands:

```bash
kool start
kool stop
kool restart
kool exec app php artisan test
kool run artisan test
kool logs app
kool status
```

`kool status` shows the original project plus all active workspaces from the source, or just the current workspace when run inside one.

Workspace stop removes only its containers and routes. An unqualified source-project stop shuts down its workspaces first, leaving unrelated projects running.

Workspace mode requires Compose's `!reset` tag. The proxy requires Docker 28+ for gateway priority to keep its published Admin API on the dedicated admin network.
