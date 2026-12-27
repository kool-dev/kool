## kool cloud watch

Watch your sites with Kool Watch: uptime, DNS, certificates

### Synopsis

Commands for Kool Watch, which checks your sites from several locations
and alerts you when one is down, slow, its DNS changes or its certificate
is about to expire: an environment of yours, or any URL.

The commands act on the environment of --domain (or KOOL_DEPLOY_DOMAIN)
when one is set, and on your team's sites otherwise. A site is named by
its id, its name or its URL, as 'kool cloud watch status' shows it.

An environment can also be watched from its kool.cloud.yml, with a
top-level watch block that each deploy applies (see the kool.cloud.yml
reference).

The team's Watch plan covers a number of sites. When a site would go past
it, the command fails with the plan-limit error (code plan_limit) and the
link where a person on the team upgrades the plan.

```
kool cloud watch COMMAND
```

### Examples

```
  kool cloud watch status
  kool cloud watch enable --domain app.example.com --path /health
  kool cloud watch enable https://www.example.com --expect 200,301
  kool cloud watch incidents --open --json
```

### Options

```
  -h, --help   help for watch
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

* [kool cloud](kool_cloud)	 - Deploy and manage apps on Kool.dev Cloud
* [kool cloud watch ack](kool_cloud_watch_ack)	 - Acknowledge an incident
* [kool cloud watch config](kool_cloud_watch_config)	 - Change the checks of a watched site
* [kool cloud watch disable](kool_cloud_watch_disable)	 - Pause watching a site
* [kool cloud watch enable](kool_cloud_watch_enable)	 - Start watching an environment or a URL
* [kool cloud watch incident](kool_cloud_watch_incident)	 - Show one incident
* [kool cloud watch incidents](kool_cloud_watch_incidents)	 - List the incidents of the watched sites
* [kool cloud watch status](kool_cloud_watch_status)	 - Show the Watch plan and how the watched sites do

