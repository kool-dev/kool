## kool cloud db help

Help about any command

### Synopsis

Help provides help for any command in the application.
Simply type db help [path to command] for full details.

```
kool cloud db help [command] [flags]
```

### Options

```
  -h, --help   help for help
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

