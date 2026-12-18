## kool cloud build

Build images now, to deploy later with --use-build

### Synopsis

Builds the images of every service of kool.cloud.yml that has a build, and
pushes them to the environment's registry on Kool.dev Cloud, without deploying.
It prints a build id: 'kool cloud deploy --use-build=ID' then deploys these
images without building anything.

In CI this lets the images build while the tests run, so the deploy that
follows them only rolls out:

  build:  kool cloud build --json   -> {"build_id": "123", ...}
  deploy: kool cloud deploy --use-build=123

The build reuses the layers of the previous build from the registry (see
'kool cloud deploy --help'), and records the digest of every image it pushed.

```
kool cloud build
```

### Examples

```
kool cloud build
kool cloud build --json
kool cloud build --platform linux/arm64
```

### Options

```
  -h, --help              help for build
      --no-cache          Build every image layer again, without importing the build cache (the cache is still saved for the next build)
      --platform string   Platform to build images for, such as linux/arm64, or a comma-separated list for a multi-platform image (default: the cluster's architecture)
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

