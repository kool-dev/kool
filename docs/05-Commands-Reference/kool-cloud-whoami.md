## kool cloud whoami

Show who kool cloud acts as, and how

### Synopsis

Shows who kool cloud commands act as: your name and email, where the token
comes from (--token, your kool cloud login, or KOOL_API_TOKEN), its kind and
scope (a login reaches every team you belong to; an API token one team, project
or environment), its permissions, the teams and projects it reaches, and when
it expires.

With --json, the answer of Kool.dev Cloud is printed on stdout, with the token
source added.

```
kool cloud whoami
```

### Examples

```
  kool cloud whoami
  kool cloud whoami --json
```

### Options

```
  -h, --help   help for whoami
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

