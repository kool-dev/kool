## kool cloud setup

Set up local configuration files for deployment

### Synopsis

Set up local configuration files for deployment: a kool.cloud.yml built from
your docker-compose.yml services.

In a terminal it asks which services to deploy, which one is public and which
port each exposes. Flags answer those questions beforehand. Without a terminal
(a coding agent, CI), with --yes, or with --output json, it never asks: it
takes the flags, and a default for the rest:

- every service that builds or names an image is deployed (--service picks them);
- the public service is "app" if it exposes a port, else the first one that
  does (--public picks it);
- a service that maps several ports exposes the first one (--port SERVICE=PORT);
- no Dockerfile is written for a service that runs an image with bind-mounted
  folders. --create-dockerfile writes a basic one for one service: the one that
  mounts the project root, else the public one, else app. No other service
  gets build: . for it.

Kool.dev Cloud deploys every docker-compose service unless kool.cloud.yml sets
deploy: false on it, so setup writes deploy: false on each service it does not
deploy. Databases and caches deployed as containers have no disk: the notes
say so.

--dry-run prints the kool.cloud.yml without writing any file.

It also writes the Kool rules for coding agents: a section between kool:begin
and kool:end markers in AGENTS.md, which Claude Code, Codex, Cursor and GitHub
Copilot read (an AGENTS.md that already has one is left as it is). An existing
CLAUDE.md gets an @AGENTS.md import, since Claude Code reads AGENTS.md only
when there is no CLAUDE.md; none is created, and nothing outside the marked
sections changes. Skip them with --no-agents-md.

```
kool cloud setup
```

### Examples

```
kool cloud setup
kool cloud setup --yes
kool cloud setup --service app --service worker --public app --port app=80 --dry-run
```

### Options

```
      --create-dockerfile     Write a basic Dockerfile, copying in the bind-mounted folders, for the service that mounts the project root (else the public one, else app)
      --dry-run               Print the kool.cloud.yml instead of writing any file
  -h, --help                  help for setup
      --no-agents-md          Don't write the Kool rules for coding agents (a section in AGENTS.md, and an @AGENTS.md import in an existing CLAUDE.md)
      --port stringToString   The port a service exposes, as SERVICE=PORT (repeatable; default: the first port it maps) (default [])
      --public string         The service the domain routes to (default without a terminal: app, else the first service that exposes a port)
      --service strings       A docker-compose service to deploy (repeatable, or comma separated; default: every service that builds or names an image)
  -y, --yes                   Don't ask: take the flags, and the default for every other question
```

### Options inherited from parent commands

```
      --domain string        Environment domain name to deploy to
      --json                 Machine-readable output, the same as --output json: results on stdout, progress on stderr, and a failure as one JSON object (error, code, hint, docs_url) on stderr
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --project string       With a kool cloud login: the id or name of the project a new environment belongs to (env: KOOL_CLOUD_PROJECT)
      --team string          With a kool cloud login: the id of the team to act on, when the domain or database does not say (env: KOOL_CLOUD_TEAM)
      --token string         Token to authenticate with Kool.dev Cloud API. Prefer the KOOL_API_TOKEN environment variable, read when --token is not given: a --token value shows up in the process list
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool cloud](kool_cloud)	 - Interact with Kool.dev Cloud and manage your deployments.

