## kool cloud db secret

Print the credentials of a database: host, port, database, username, password and URL

### Synopsis

Prints the credentials an application uses to connect to the database ID or
NAME (as 'kool cloud db list' shows it): host, port, database, username,
password and a connection URL. The host is the address inside the cluster;
from your machine, open a tunnel with 'kool cloud tunnel --database NAME'.

The credentials are printed on stdout only. --field prints one value alone,
for scripts. With --json, the answer is printed as one JSON object (with
--field, an object holding that one field).

Every read is recorded in your team's activity log. Admin passwords are never
returned: an engine with no application user has no password here.

```
kool cloud db secret ID|NAME
```

### Examples

```
  kool cloud db secret db-orders
  kool cloud db secret 42 --field password
  kool cloud db secret db-orders --json
```

### Options

```
      --field string   Print only this value: host, port, database, username, password, url
  -h, --help           help for secret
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

