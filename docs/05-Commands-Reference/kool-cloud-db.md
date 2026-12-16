## kool cloud db

List the databases of your team on Kool.dev Cloud, and read their credentials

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
      --domain string        Environment domain name to deploy to
      --json                 Machine-readable output, the same as --output json: results on stdout, progress on stderr, and a failure as one JSON object (error, code, hint, docs_url) on stderr
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --project string       With a kool cloud login: the id or name of the project a new environment belongs to (env: KOOL_CLOUD_PROJECT)
      --team string          With a kool cloud login: the id of the team to act on, when the domain or database does not say (env: KOOL_CLOUD_TEAM)
      --token string         Token to authenticate with Kool.dev Cloud API. Prefer the KOOL_API_TOKEN environment variable, read when --token is not given: a --token value shows up in the process list
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool cloud](kool_cloud)	 - Interact with Kool.dev Cloud and manage your deployments.
* [kool cloud db list](kool_cloud_db_list)	 - List the databases your API token reaches
* [kool cloud db secret](kool_cloud_db_secret)	 - Print the credentials of a database: host, port, database, username, password and URL

