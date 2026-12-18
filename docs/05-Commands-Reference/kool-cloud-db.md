## kool cloud db

List databases and read their credentials

### Synopsis

Commands for the databases of your team on Kool.dev Cloud: the managed
databases Kool.dev Cloud runs in a cluster, and the shared databases of your
environments' services.

A database is named by its id or its name, as 'kool cloud db list' and the
dashboard show them. The API token (KOOL_API_TOKEN) needs the 'database'
permission. A token scoped to one environment reaches only the managed
databases linked to that environment, and that environment's shared ones.

```
kool cloud db COMMAND
```

### Options

```
  -h, --help   help for db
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
* [kool cloud db list](kool_cloud_db_list)	 - List the databases your API token reaches
* [kool cloud db secret](kool_cloud_db_secret)	 - Print the credentials of a database

