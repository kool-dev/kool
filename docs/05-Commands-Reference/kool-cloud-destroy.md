## kool cloud destroy

Delete an environment from Kool.dev Cloud

### Synopsis

Schedule the deletion of the environment named by --domain (or
KOOL_DEPLOY_DOMAIN) from Kool.dev Cloud. It cannot be undone.

```
kool cloud destroy
```

### Examples

```
kool cloud destroy --domain staging.example.com
```

### Options

```
  -h, --help   help for destroy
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

