## kool restart

Restart running service containers

### Synopsis

Restart running service containers: the same as 'kool stop' followed by 'kool start'.

```
kool restart
```

### Options

```
  -h, --help      help for restart
      --purge     Remove all persistent data from volume mounts on containers
      --rebuild   Updates and builds service's images
```

### Options inherited from parent commands

```
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool](kool)	 - Cloud native environments made easy

