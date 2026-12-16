## kool cloud destroy

Delete an environment from Kool.dev Cloud

### Synopsis

Schedule the deletion of the environment named by --domain (or
KOOL_DEPLOY_DOMAIN) from Kool.dev Cloud. It cannot be undone.

In a terminal it asks you to type the environment's domain to confirm;
any other answer, or none (Ctrl-D), fails with exit code 1 and deletes
nothing. Without a terminal (CI, a coding agent) or with --json, it never
asks: it needs --yes, and fails without it, before anything is deleted.

```
kool cloud destroy
```

### Examples

```
kool cloud destroy --domain staging.example.com
kool cloud destroy --domain staging.example.com --yes
```

### Options

```
  -h, --help   help for destroy
  -y, --yes    Destroy without asking to confirm (required without a terminal, and with --json)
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

* [kool cloud](kool_cloud)	 - Deploy and manage apps on Kool.dev Cloud

