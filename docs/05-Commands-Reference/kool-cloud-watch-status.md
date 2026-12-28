## kool cloud watch status

Show the Watch plan and how the watched sites do

### Synopsis

Shows the team's Kool Watch plan (the sites it covers, and how many are
watched), then each watched site: its status, its uptime over 30 days, its
median response time, its DNS and the days left on its certificate. A site
whose checks are paused, as when its environment is stopped, shows as
paused, with the reason below the table.

Only the environment of --domain (or KOOL_DEPLOY_DOMAIN) when one is set;
--all lists every site of the team. With --json, the answer of Kool.dev
Cloud is printed on stdout as it is: {plan, sites}.

```
kool cloud watch status
```

### Examples

```
  kool cloud watch status
  kool cloud watch status --all --json
```

### Options

```
      --all    Every site of the team, even with an environment set
  -h, --help   help for status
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

