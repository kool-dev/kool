## kool cloud tunnel

Open a local port to a service of a Kool.dev Cloud environment or to a database

### Synopsis

Opens a tunnel from a local port, on 127.0.0.1 only, to a port of SERVICE in
the environment set by --domain (or KOOL_DEPLOY_DOMAIN), or to the database
--database ID or NAME, as 'kool cloud db list' and the dashboard show it (no
domain needed). It prints the address to connect
to - a full URL for a database, with the password masked unless --show-password -
and stays open until Ctrl-C, reconnecting on the same local port if the
connection drops. Ctrl-C closes the tunnel and exits with status 0.

A tunnel lasts at most its session's maximum duration (8h): then it closes
itself and the command exits with status 1; run it again to reopen it. It
also exits with status 1 when Kool.dev Cloud ends the session.

A service listening on several ports needs --port. Without --local-port a
free local port is picked.

With --json, the connection details are printed on stdout as one JSON object
once the tunnel is open (the password only with --show-password), and
everything else goes to stderr.

The API token (KOOL_API_TOKEN) needs the 'exec' permission for a service and
the 'database' permission for a database.

```
kool cloud tunnel [SERVICE] [--database ID|NAME]
```

### Examples

```
  kool cloud tunnel database --domain app.example.com
  kool cloud tunnel app --port 8080 --local-port 8080
  kool cloud tunnel --database db-orders
  kool cloud tunnel --database 42 --show-password --json
```

### Options

```
      --database string   ID or NAME of the database to open a tunnel to, instead of a SERVICE (kool cloud db list shows them)
  -h, --help              help for tunnel
      --json              Print the connection details as one JSON object on stdout once open; everything else goes to stderr
      --local-port int    Local port to listen on (127.0.0.1); a free one by default
      --port int          Port of the SERVICE to reach, when it listens on several
      --show-password     Print the database password instead of masking it
```

### Options inherited from parent commands

```
      --domain string        Environment domain name to deploy to
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --project string       With a kool cloud login: the id or name of the project a new environment belongs to (env: KOOL_CLOUD_PROJECT)
      --team string          With a kool cloud login: the id of the team to act on, when the domain or database does not say (env: KOOL_CLOUD_TEAM)
      --token string         Token to authenticate with Kool.dev Cloud API. Prefer the KOOL_API_TOKEN environment variable, read when --token is not given: a --token value shows up in the process list
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool cloud](kool_cloud)	 - Interact with Kool.dev Cloud and manage your deployments.

