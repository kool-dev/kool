## kool cloud

Interact with Kool.dev Cloud and manage your deployments.

### Synopsis

The cloud subcommand encapsulates a set of APIs to interact with Kool.dev Cloud and deploy, access and tail logs from your deployments.

Authentication: run kool cloud login to act as yourself, in every team you belong to,
or set an API token in the KOOL_API_TOKEN environment variable. Prefer it over the --token
flag, whose value shows up in the process list (ps) and in your shell history.
Precedence: --token, then your login, then KOOL_API_TOKEN (see kool cloud login --help).

### Examples

```
kool cloud deploy
```

### Options

```
      --domain string    Environment domain name to deploy to
  -h, --help             help for cloud
      --json             Machine-readable output, the same as --output json: results on stdout, progress on stderr, and a failure as one JSON object (error, code, hint, docs_url) on stderr
      --project string   With a kool cloud login: the id or name of the project a new environment belongs to (env: KOOL_CLOUD_PROJECT)
      --team string      With a kool cloud login: the id of the team to act on, when the domain or database does not say (env: KOOL_CLOUD_TEAM)
      --token string     Token to authenticate with Kool.dev Cloud API. Prefer the KOOL_API_TOKEN environment variable, read when --token is not given: a --token value shows up in the process list
```

### Options inherited from parent commands

```
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool](kool)	 - Cloud native environments made easy
* [kool cloud build](kool_cloud_build)	 - Build and push the images of a deploy, to deploy later with --use-build
* [kool cloud db](kool_cloud_db)	 - List the databases of your team on Kool.dev Cloud, and read their credentials
* [kool cloud deploy](kool_cloud_deploy)	 - Deploy a local application to a Kool.dev Cloud environment
* [kool cloud destroy](kool_cloud_destroy)	 - Destroy an environment deployed to Kool.dev Cloud
* [kool cloud exec](kool_cloud_exec)	 - Execute a command inside a running service container deployed to Kool.dev Cloud
* [kool cloud login](kool_cloud_login)	 - Log in to Kool.dev Cloud as yourself, in every team you belong to
* [kool cloud logout](kool_cloud_logout)	 - Revoke your kool cloud login and forget it on this computer
* [kool cloud logs](kool_cloud_logs)	 - See the logs of running service container deployed to Kool.dev Cloud
* [kool cloud setup](kool_cloud_setup)	 - Set up local configuration files for deployment
* [kool cloud tunnel](kool_cloud_tunnel)	 - Open a local port to a service of a Kool.dev Cloud environment or to a database
* [kool cloud whoami](kool_cloud_whoami)	 - Show who kool cloud commands act as, with which token, and where

