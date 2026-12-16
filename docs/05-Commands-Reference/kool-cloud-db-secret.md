## kool cloud db secret

Print the credentials of a database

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
      --domain string        Domain of the environment to act on (or KOOL_DEPLOY_DOMAIN)
      --json                 Machine-readable output, the same as --output json: the result as JSON on stdout, progress on stderr
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --token string         Kool.dev Cloud API token; prefer the KOOL_API_TOKEN environment variable, as a --token value shows up in the process list
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool cloud db](kool_cloud_db)	 - List databases and read their credentials

