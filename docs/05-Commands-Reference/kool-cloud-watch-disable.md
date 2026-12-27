## kool cloud watch disable

Pause watching a site

### Synopsis

Pauses SITE (its id, name or URL), or the environment of --domain (or
KOOL_DEPLOY_DOMAIN) when none is given: it is not checked, nor counted in
the plan, until 'kool cloud watch enable' resumes it. Its history is kept.

An environment watched from the watch block of its kool.cloud.yml stays
paused too: its next deploys save the block's checks, but do not resume it.

```
kool cloud watch disable [SITE]
```

### Examples

```
  kool cloud watch disable --domain app.example.com
  kool cloud watch disable 12
```

### Options

```
  -h, --help   help for disable
```

### Options inherited from parent commands

```
      --domain string        Domain of the environment to act on (or KOOL_DEPLOY_DOMAIN)
      --json                 Machine-readable output, the same as --output json: the result as JSON on stdout, progress on stderr
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --project string       With a kool cloud login: the id or name of the project a new environment belongs to (env: KOOL_CLOUD_PROJECT)
      --team string          With a kool cloud login: the id of the team to act on, when the domain or database does not say (env: KOOL_CLOUD_TEAM)
      --token string         Kool.dev Cloud API token, ahead of your login and KOOL_API_TOKEN; prefer the environment variable, as a --token value shows up in the process list
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool cloud watch](kool_cloud_watch)	 - Watch your sites with Kool Watch: uptime, DNS, certificates

