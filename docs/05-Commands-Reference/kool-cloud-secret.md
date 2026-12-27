## kool cloud secret

Set, list and remove the secrets of an environment

### Synopsis

Commands for the secrets of an environment on Kool.dev Cloud: environment
variables, such as API keys, whose value can be set, replaced or removed, but
never read back.

The environment is the one of --domain or KOOL_DEPLOY_DOMAIN. The API token
needs the 'secrets' permission, which a token with every permission and a
'kool cloud login' don't have until someone selects it on the token's page.

The environment's own code, and anyone who may run commands in it, can read
the values. They are not available while images are built.

```
kool cloud secret COMMAND
```

### Options

```
  -h, --help   help for secret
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
* [kool cloud secret list](kool_cloud_secret_list)	 - List the names of an environment's secrets
* [kool cloud secret rm](kool_cloud_secret_rm)	 - Remove a secret
* [kool cloud secret set](kool_cloud_secret_set)	 - Set or replace a secret

