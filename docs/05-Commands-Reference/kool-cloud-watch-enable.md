## kool cloud watch enable

Start watching an environment or a URL

### Synopsis

Starts watching URL, or the environment of --domain (or KOOL_DEPLOY_DOMAIN)
when no URL is given. A site already watched is resumed if it was paused,
and gets the checks the flags set. An environment's site is found whatever
path it checks; --path names one when the environment has several.

The flags set the checks; Kool Watch's defaults apply to the rest. When the
team's Watch plan has no room for one more site, the command fails with the
plan-limit error (code plan_limit, exit code 1) and the link where a person
on the team upgrades the plan.

```
kool cloud watch enable [URL]
```

### Examples

```
  kool cloud watch enable --domain app.example.com
  kool cloud watch enable --domain app.example.com --path /health --contains ok
  kool cloud watch enable https://www.example.com --expect 200,301 --dns A,MX
```

### Options

```
      --alert-delay int       Minutes a site stays down before an alert (0 to 60)
      --contains string       Text the response must contain
      --dns strings           DNS record types to follow for changes: A, AAAA, CNAME, MX, NS, TXT, CAA
      --expect ints           The HTTP status codes that mean up, such as 200 or 200,301 (default: any 2xx or 3xx)
  -h, --help                  help for enable
      --not-contains string   Text the response must not contain
      --path string           The path to check, such as /health (default /)
      --slow-ms int           A response slower than this many milliseconds is slow (100 to 30000)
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

