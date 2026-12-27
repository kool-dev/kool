## kool cloud secret set

Set or replace a secret

### Synopsis

Sets the secret NAME of the environment, or replaces its value. The value is
asked for without showing it or, without a terminal, read from stdin. It is
never an argument: those show up in the process list and in your shell history.

One line break at the end of what comes from stdin is left out. A value may
have several lines, up to 16 KB.

```
kool cloud secret set NAME
```

### Examples

```
  kool cloud secret set STRIPE_KEY --domain app.example.com
  kool cloud secret set STRIPE_KEY --domain app.example.com < stripe.key
  op read op://team/stripe/key | kool cloud secret set STRIPE_KEY --domain app.example.com
```

### Options

```
  -h, --help   help for set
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

