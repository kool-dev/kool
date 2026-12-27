## kool cloud

Deploy and manage apps on Kool.dev Cloud

### Synopsis

Deploy the app in this folder to Kool.dev Cloud, then reach what you
deployed: the logs and a shell of its containers, a tunnel to a port or to a
database. Kool Watch checks that it stays up.

Authenticate with kool cloud login to act as yourself, in every team you
belong to, or with an API token in the KOOL_API_TOKEN environment variable:
prefer it over --token, whose value shows up in the process list (ps) and in
your shell history. Precedence: --token, then your login, then KOOL_API_TOKEN
(see kool cloud login --help).

--json (the same as --output json) prints the result as JSON on stdout and
progress on stderr; a failure is one JSON object (error, code, hint, docs_url)
on stderr.

```
kool cloud COMMAND [flags]
```

### Examples

```
kool cloud login
kool cloud setup
kool cloud deploy --domain app.example.com
kool cloud logs app --follow
kool cloud exec app -- sh
```

### Options

```
      --domain string    Domain of the environment to act on (or KOOL_DEPLOY_DOMAIN)
  -h, --help             help for cloud
      --json             Machine-readable output, the same as --output json: the result as JSON on stdout, progress on stderr
      --project string   With a kool cloud login: the id or name of the project a new environment belongs to (env: KOOL_CLOUD_PROJECT)
      --team string      With a kool cloud login: the id of the team to act on, when the domain or database does not say (env: KOOL_CLOUD_TEAM)
      --token string     Kool.dev Cloud API token, ahead of your login and KOOL_API_TOKEN; prefer the environment variable, as a --token value shows up in the process list
```

### Options inherited from parent commands

```
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool](kool)	 - Cloud native environments made easy
* [kool cloud build](kool_cloud_build)	 - Build images now, to deploy later with --use-build
* [kool cloud db](kool_cloud_db)	 - List databases and read their credentials
* [kool cloud deploy](kool_cloud_deploy)	 - Deploy this app to a Kool.dev Cloud environment
* [kool cloud destroy](kool_cloud_destroy)	 - Delete an environment from Kool.dev Cloud
* [kool cloud exec](kool_cloud_exec)	 - Run a command in a deployed service container
* [kool cloud login](kool_cloud_login)	 - Log in as yourself, across all your teams
* [kool cloud logout](kool_cloud_logout)	 - Revoke your login on this computer
* [kool cloud logs](kool_cloud_logs)	 - Show the logs of a deployed service container
* [kool cloud secret](kool_cloud_secret)	 - Set, list and remove the secrets of an environment
* [kool cloud setup](kool_cloud_setup)	 - Create kool.cloud.yml from docker-compose.yml
* [kool cloud tunnel](kool_cloud_tunnel)	 - Open a local port to a deployed service or a database
* [kool cloud watch](kool_cloud_watch)	 - Watch your sites with Kool Watch: uptime, DNS, certificates
* [kool cloud whoami](kool_cloud_whoami)	 - Show who kool cloud acts as, and how

