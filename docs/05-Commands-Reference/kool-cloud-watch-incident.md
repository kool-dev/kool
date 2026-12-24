## kool cloud watch incident

Show one incident

### Synopsis

Shows the incident ID, as 'kool cloud watch incidents' lists it: what
happened to which site, when it started, was confirmed, alerted, resolved
and acknowledged, whether a deploy was running, and what each location saw.

```
kool cloud watch incident ID
```

### Examples

```
  kool cloud watch incident 481
  kool cloud watch incident 481 --json
```

### Options

```
  -h, --help   help for incident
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

