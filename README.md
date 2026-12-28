<p align="center"><a href="https://kool.dev" target="_blank"><img src="https://kool.dev/img/logo.png" width="400" alt="kool - cloud native dev tool"></a></p>


<p align="center">
<a href="https://goreportcard.com/report/github.com/kool-dev/kool"><img src="https://goreportcard.com/badge/github.com/kool-dev/kool" alt="Go Report Card"></a>
<a href="https://codecov.io/gh/kool-dev/kool"><img src="https://codecov.io/gh/kool-dev/kool/branch/main/graph/badge.svg" alt="codecov"></a>
<a href="https://github.com/kool-dev/kool/workflows/docker"><img src="https://github.com/kool-dev/kool/workflows/docker/badge.svg" alt="Docker Hub"></a>
<a href="https://github.com/kool-dev/kool/workflows/golangci-lint"><img src="https://github.com/kool-dev/kool/workflows/golangci-lint/badge.svg" alt="Golang CI Lint"></a>
<a href="https://codeclimate.com/github/kool-dev/kool/maintainability"><img src="https://api.codeclimate.com/v1/badges/1511f826de92d2ab39cc/maintainability" alt="Maintainability"></a>
<a href="https://kool.dev/slack"><img src="https://img.shields.io/badge/Join%20Slack-kool--dev-orange?logo=slack" alt="Join Slack Kool community"></a>
<a href="https://github.com/sindresorhus/awesome"><img src="https://cdn.rawgit.com/sindresorhus/awesome/d7305f38d29fed78fa85652e3a63e154dd8e8829/media/badge.svg" alt="Awesome"></a>
</p>

## About `kool`

**Kool** is a CLI tool that brings the complexities of modern software development environments down to earth - making these environments lightweight, fast and reproducible. It reduces the complexity and learning curve of _Docker_ containers for local environments, and offers a simplified interface for using _Kubernetes_ to deploy staging and production environments to the cloud.

**Kool** gets your local development environment up and running easily and quickly, so you have more time to build a great application. When the time is right, you can then use Kool.dev Cloud to deploy and share your work with the world!

**Kool** is suitable for solo developers and teams of all sizes. It provides a hassle-free way to handle the Docker basics and immediately start using containers for development, while simultaneously guaranteeing no loss of control over more specialized Docker environments.

[Learn more at kool.dev](https://kool.dev).

## Local workspaces and agents

`kool workspace create feature` makes an independent checkout, including ignored
files and pending edits. Use `--copy` to permit a full copy on filesystems
without cloning. Read [Workspaces](docs/15-Snippets/Workspaces.md) for Compose,
the Go development proxy and migration from Caddy.

Release builds embed a compressed Linux listener for Docker. A plain `go build`
embeds listener source and uses Docker's `golang:1.26` image to compile it on
first use. For a local packaged build on Linux or macOS:

```sh
CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o integration/listener ./services/proxy/listener
gzip -nc integration/listener > services/proxy/listener.gz
go build -o kool .
rm integration/listener services/proxy/listener.gz
```

Run `kool guide list --json` for offline help. `kool skill install` adds
`.agents/skills/kool-mcp/SKILL.md` without overwriting local changes.
The [OpenCode plugin](plugins/opencode/) also supports the workspace CLI.

For local MCP, configure a stdio client with the absolute path to `kool`
and arguments `["-w", "/trusted/project", "mcp"]`. This is separate from
the hosted OAuth server configured by `kool agents install`. The default
tools inspect the project, scripts, workspaces, services, logs and proxy.
Add `--allow-workspaces` for creation and deletion, `--allow-run` for service
changes and scripts, `--cloud` for Cloud logs and deployment status, and
both `--cloud --allow-deploy` for deployments. Require approval in the client
as well as `confirm: true` on mutations. Scripts execute with host privileges;
logs and command output can contain secrets.

## Installation

Requirements: Kool is powered by [Docker](https://docs.docker.com/get-docker/). If you haven't done so already, you first need to [install Docker and the kool CLI](https://kool.dev/docs/getting-started/installation).

**Important**: make sure you are running the latest version of Docker and that you do have Compose V2 available (`docker compose`). You can read more about [Compose V2 release via its documentation](https://docs.docker.com/compose/reference/). Checkout out instructions for [installing Docker Compose V2 in the official documentation](https://docs.docker.com/compose/install/#scenario-two-install-the-compose-plugin).

### For Linux and MacOS

Install **kool** by running the following script. It will download the latest **kool** binary from [https://github.com/kool-dev/kool/releases](https://github.com/kool-dev/kool/releases), and save it in your `/usr/local/bin` folder.

```bash
curl -fsSL https://kool.dev/install | bash
```

### For Windows

Build the native CLI with `go build -o kool.exe .` or use the
`kool-windows-amd64.exe` release asset when available. Use Docker Desktop
with Linux containers for Compose. On NTFS pass `--copy` when creating a
workspace. [WSL](https://learn.microsoft.com/en-us/windows/wsl/install) with
[Docker integration](https://docs.docker.com/desktop/wsl/) remains an option
for projects with Unix shell scripts.

### In CI pipelines

For CI/CD use cases — most commonly **GitLab CI** with a `docker:dind` service — we publish a pre-built image at [**kooldev/kool**](https://hub.docker.com/r/kooldev/kool) that bundles `kool` together with `docker`, `docker compose`, `git`, and `bash`. See the [CI Integration guide](docs/01-Getting-Started/5-CI-Integration.md) for the DinD sidecar pattern and example `.gitlab-ci.yml` / GitHub Actions configs, plus a [known security caveat](docs/01-Getting-Started/5-CI-Integration.md#known-security-caveat) about CVEs inherited from the upstream `docker:X-cli` base image.

### For coding agents

Set up Claude Code, Cursor, OpenAI Codex, GitHub Copilot or any agent that reads `AGENTS.md` to use **kool** and deploy to Kool Cloud:

```bash
kool agents install
```

It downloads the Kool skills and rules from [kool.dev](https://kool.dev/skills.json), places them where each agent reads them, and registers the [Kool MCP server](https://kool.dev/docs/mcp) (`https://kool.dev/mcp`; your agent signs you in, no token is written). An agent runs it with its own ID, for example `kool agents install --agent claude`. See the [Coding Agents guide](docs/01-Getting-Started/6-Coding-Agents.md).

## Getting Started

It's really easy to get started with `kool`. Check out our [Getting Started documentation for a generic PHP web app](https://kool.dev/docs/getting-started/starting-new-project).

To help you start building real-world applications, we've created Kool Presets as a starting point for some popular frameworks and stacks.

### Available Presets

#### Popular stacks and frameworks

- **Node**: [NestJS](docs/03-Presets/NestJS.md), [AdonisJs](docs/03-Presets/AdonisJs.md), [Express.js](/docs/03-Presets/ExpressJS.md)
- **PHP**: [Laravel](docs/03-Presets/Laravel.md), [Laravel Octane](docs/03-Presets/Laravel+Octane.md), [Symfony](docs/03-Presets/Symfony.md), [CodeIgniter](docs/03-Presets/CodeIgniter.md)
- **Javascript**: [Next.js](docs/03-Presets/NextJS.md), [NuxtJS](docs/03-Presets/NuxtJS.md), [Bun](docs/03-Presets/Bun.md)
- **Java**: [Java with Gradle](docs/03-Presets/Java.md), [Spring Boot](docs/03-Presets/SpringBoot.md)
- **Others**: [Hugo](docs/03-Presets/Hugo.md), [WordPress](docs/03-Presets/WordPress.md)

#### Monorepo structures

It's a common challange mixing up different frameworks for the frontned and a backend API. Working with containers and having them both working an communicating properly can be a huge differential for good development experience and productivity.

Check out our pre-shaped [mono-repo structures](https://monorepo.tools/#what-is-a-monorepo) in a single preset:

- [Monorepo NestJS + Next.js](docs/03-Presets/2-Monorepo-NestJS-with-NextJS.md) with Typescript on both the frontend and the backend.

> If you don't see your favorite framework in the list above, please let us know by creating a GitHub issue, or, better yet, feel free to submit a PR!

## Documentation

Read the documentation at [**https://kool.dev/docs**](https://kool.dev/docs) or [docs/](docs/).

### Git worktrees and Rift workspaces

Run selected app services separately in each workspace while sharing infrastructure you choose, with hostname-based routing and Vite HMR through Kool's managed proxy. See the [workspace guide](docs/15-Snippets/Workspaces.md) and the runnable [Node + Vite example](https://github.com/kool-dev/kool-worktree-example). This feature requires a Kool build containing workspace support; see the example's prerequisites while it is unreleased.

## Community, Contributing and Support

We invite you to contribute and help in our mission of making software development *kool* for everyone.

- [Issues](/issues) are the primary channel for bringing issues and proposals to our attention.
- [Kool on Slack](https://kool.dev/slack) is a great place to get help and interact with Kool developers.
- Learn how to get involved by reading our [contributing guide](CONTRIBUTING.md).

## Roadmap

Our work is organized according to a loosely defined but clear roadmap. Check out [the Roadmap page](https://blog.kool.dev/page/roadmap) on [our blog](https://blog.kool.dev/).

## Security

If you find a security issue, please let us know right away, before making it public, by creating a GitHub issue. We'll take action as soon as possible. You can email questions and concerns to `contact@kool.dev`.

For known CVEs inherited by the `kooldev/kool` Docker image from its upstream `docker:X-cli` base, see the [known security caveat](docs/01-Getting-Started/5-CI-Integration.md#known-security-caveat) in the CI Integration guide. These affect only users running the published Docker image in CI pipelines — the native **kool** binary installed via `curl | bash` is unaffected.

## License

The MIT License (MIT). Please see [License File](LICENSE.md) for more information.
