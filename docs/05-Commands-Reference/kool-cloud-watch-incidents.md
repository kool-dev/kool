## kool cloud watch incidents

List the incidents of the watched sites

### Synopsis

Lists the latest incidents of the team's watched sites (a site down, slow,
its DNS changed, its certificate expiring or invalid), newest first; --open
only the ones still going on. Only the site of --site, else the site of the
environment of --domain (or KOOL_DEPLOY_DOMAIN) when one is set; --all lists
every site's.

With --json, the answer of Kool.dev Cloud is printed on stdout as it is:
{incidents}.

```
kool cloud watch incidents
```

### Examples

```
  kool cloud watch incidents --open
  kool cloud watch incidents --domain app.example.com
  kool cloud watch incidents --site 12 --json
```

### Options

```
      --all           Every site's incidents, even with an environment set
  -h, --help          help for incidents
      --limit int     How many incidents to list (default 20)
      --open          Only the incidents still going on
      --site string   Only the incidents of this site (its id, name or URL)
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

