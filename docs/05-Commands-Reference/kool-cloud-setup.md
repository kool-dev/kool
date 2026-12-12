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
  folders (--create-dockerfile writes a basic one).

--dry-run prints the kool.cloud.yml without writing any file.

It also writes the Kool rules for coding agents: a section between kool:begin
and kool:end markers in AGENTS.md, and a CLAUDE.md that imports it (Claude Code
reads CLAUDE.md). Skip them with --no-agents-md.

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
      --create-dockerfile     Write a basic Dockerfile for a service that runs an image with bind-mounted folders, copying them in
      --dry-run               Print the kool.cloud.yml instead of writing any file
  -h, --help                  help for setup
      --no-agents-md          Don't write the Kool rules for coding agents into AGENTS.md and CLAUDE.md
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
      --token string         Token to authenticate with Kool.dev Cloud API. Prefer the KOOL_API_TOKEN environment variable, read when --token is not given: a --token value shows up in the process list
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool cloud](kool_cloud)	 - Interact with Kool.dev Cloud and manage your deployments.

