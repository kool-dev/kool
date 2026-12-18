## kool share

Share your local environment on the Internet

### Synopsis

Live share your local environment on the Internet using an HTTP tunnel.

```
kool share
```

### Options

```
  -h, --help               help for share
      --port uint          The port from the target service that should be shared. If not provided, it will default to port 80.
      --service string     The name of the local service container you want to share. (default "app")
      --subdomain string   The subdomain used to generate your public https://subdomain.kool.live URL.
```

### Options inherited from parent commands

```
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool](kool)	 - Cloud native environments made easy

