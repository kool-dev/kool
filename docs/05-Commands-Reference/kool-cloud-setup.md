## kool cloud setup

Set up local configuration files for deployment

### Synopsis

Set up local configuration files for deployment: a kool.cloud.yml built from
your docker-compose.yml services, after asking which ones to deploy.

It also writes the Kool rules for coding agents: a section between kool:begin
and kool:end markers in AGENTS.md, and a CLAUDE.md that imports it (Claude Code
reads CLAUDE.md). Skip them with --no-agents-md.

```
kool cloud setup
```

### Options

```
  -h, --help           help for setup
      --no-agents-md   Don't write the Kool rules for coding agents into AGENTS.md and CLAUDE.md
```

### Options inherited from parent commands

```
      --domain string        Environment domain name to deploy to
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --token string         Token to authenticate with Kool.dev Cloud API. Prefer the KOOL_API_TOKEN environment variable, read when --token is not given: a --token value shows up in the process list
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool cloud](kool_cloud)	 - Interact with Kool.dev Cloud and manage your deployments.

