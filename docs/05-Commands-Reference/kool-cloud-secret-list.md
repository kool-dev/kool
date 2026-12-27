## kool cloud secret list

List the names of an environment's secrets

### Synopsis

Lists the names of the environment's secrets and when each one was last set,
never a value. It also says when the environment needs a redeploy or a restart
to see them as they are now.

```
kool cloud secret list
```

### Examples

```
  kool cloud secret list --domain app.example.com
  kool cloud secret list --domain app.example.com --json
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

* [kool cloud secret](kool_cloud_secret)	 - Set, list and remove the secrets of an environment

