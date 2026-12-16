## kool cloud login

Log in to Kool.dev Cloud as yourself, in every team you belong to

### Synopsis

Logs the kool CLI in to Kool.dev Cloud as you. The login acts as your user,
in every team you belong to, with what you may do there: deploy, run commands,
read logs and database credentials. It is stored in ~/.kool/credentials.json
(readable by you only), lasts 90 days, shows up on the API tokens page of your
account as "kool CLI login on <this computer>", and can be revoked there or with
kool cloud logout.

kool cloud login shows a one-time code and opens Kool.dev in your browser, where
you approve it. On a server or over SSH, pass --no-browser and open the link
on any device where you are logged in to Kool.dev.

On a computer without a browser at hand, you can also pipe an API token:
kool cloud login --with-token reads it from stdin, never from the command line.
CI should not log in: give it an API token in KOOL_API_TOKEN. A login stored on
a shared runner would be used by every later job instead of its own token.

Which token a kool cloud command uses: --token, when given; otherwise your
login; otherwise the KOOL_API_TOKEN environment variable. So a project .env
that sets KOOL_API_TOKEN does not override your login on your machine, and CI
without a login keeps using KOOL_API_TOKEN. Each command says on stderr whose
authority it acts under.

With a login, a command finds the team from the environment's domain or the
database it names. To create a new environment, say which project it belongs to
with --project (or KOOL_CLOUD_PROJECT); when a request needs a team, --team (or
KOOL_CLOUD_TEAM).

```
kool cloud login
```

### Examples

```
  kool cloud login
  kool cloud login --no-browser
  echo "$KOOL_TOKEN" | kool cloud login --with-token
```

### Options

```
  -h, --help         help for login
      --no-browser   Do not open a browser: print the link and the code to open on any device
      --with-token   Read an API token from stdin and store it as your login, instead of the browser flow (CI should use KOOL_API_TOKEN instead)
```

### Options inherited from parent commands

```
      --domain string        Environment domain name to deploy to
      --json                 Machine-readable output, the same as --output json: results on stdout, progress on stderr, and a failure as one JSON object (error, code, hint, docs_url) on stderr
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --project string       With a kool cloud login: the id or name of the project a new environment belongs to (env: KOOL_CLOUD_PROJECT)
      --team string          With a kool cloud login: the id of the team to act on, when the domain or database does not say (env: KOOL_CLOUD_TEAM)
      --token string         Token to authenticate with Kool.dev Cloud API. Prefer the KOOL_API_TOKEN environment variable, read when --token is not given: a --token value shows up in the process list
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool cloud](kool_cloud)	 - Interact with Kool.dev Cloud and manage your deployments.

