## kool cloud watch config

Change the checks of a watched site

### Synopsis

Changes the checks of SITE (its id, name or URL): only what the flags set.
An empty --contains or --not-contains removes that check.

An environment watched from the watch block of its kool.cloud.yml gets the
block's checks again on its next deploy: change them there instead.

```
kool cloud watch config SITE
```

### Examples

```
  kool cloud watch config 12 --path /health --slow-ms 1500
  kool cloud watch config app.example.com --contains ""
```

### Options

```
      --alert-delay int       Minutes a site stays down before an alert (0 to 60)
      --contains string       Text the response must contain
      --dns strings           DNS record types to follow for changes: A, AAAA, CNAME, MX, NS, TXT, CAA
      --expect ints           The HTTP status codes that mean up, such as 200 or 200,301 (default: any 2xx or 3xx)
  -h, --help                  help for config
      --name string           The name the site is shown with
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

