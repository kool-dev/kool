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

* [kool cloud db](kool_cloud_db)	 - List the databases of your team on Kool.dev Cloud, and read their credentials

