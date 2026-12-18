## kool cloud deploy

Deploy this app to a Kool.dev Cloud environment

### Synopsis

Deploy a local application to a Kool.dev Cloud environment.

Images are built on this machine for the CPU architecture of the cluster
being deployed to, which Kool.dev Cloud reports: linux/amd64 on the shared
cloud, and linux/amd64 or linux/arm64 on your own cluster. When it does not
report one, images are built for linux/amd64. --platform builds for another
platform (linux/arm64, or just arm64), and Kool.dev Cloud refuses it before
the build when the cluster cannot run it. A comma-separated list
(linux/amd64,linux/arm64) is passed to docker as it is, to build a
multi-platform image; it is not checked against the cluster.

Building for an architecture other than this machine's runs under emulation
(QEMU), which is slow, and some JavaScript bundlers (Next.js Turbopack,
esbuild, Rolldown) can crash under it. Build architecture-independent output
in a stage running natively, and only install native dependencies in the
final stage (FROM --platform=$BUILDPLATFORM needs BuildKit, Docker's default
builder since Docker 23):

    FROM --platform=$BUILDPLATFORM node:24-slim AS build
    WORKDIR /app
    COPY . .
    RUN npm ci && npm run build

    FROM node:24-slim
    WORKDIR /app
    COPY package*.json ./
    RUN npm ci --omit=dev
    COPY --from=build /app/dist ./dist

```
kool cloud deploy
```

### Examples

```
kool cloud deploy
kool cloud deploy --domain app.example.com --www-redirect
kool cloud deploy --use-build=123 --json
```

### Options

```
      --domain-extra stringArray   List of extra domain aliases
  -h, --help                       help for deploy
      --no-cache                   Build every image layer again, without importing the build cache (the cache is still saved for the next build)
      --platform string            Platform to build images for, such as linux/arm64, or a comma-separated list for a multi-platform image (default: the cluster's architecture, or linux/amd64 when Kool.dev Cloud does not report it)
      --timeout uint               Timeout in minutes for waiting the deployment to finish (default: 15 minutes, or longer when Kool.dev Cloud reports a later deadline for the deploy)
      --use-build string           Deploy the images of an earlier 'kool cloud build' (its build id) instead of building them now
      --www-redirect               Redirect www to non-www domain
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

