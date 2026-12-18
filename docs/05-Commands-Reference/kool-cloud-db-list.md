## kool cloud db list

List the databases your API token reaches

### Synopsis

Lists the databases your API token reaches: name, kind (managed or shared),
engine, version, status, where it runs (the cluster of a managed database, the
environment and service of a shared one) and id.

With --json, the rows are printed on stdout as one JSON array, as Kool.dev
Cloud returns them, including the command that opens a tunnel to each one.

```
kool cloud db list
```

### Examples

```
  kool cloud db list
  kool cloud db list --json
```

### Options

```
  -h, --help   help for list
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

* [kool cloud db](kool_cloud_db)	 - List databases and read their credentials

