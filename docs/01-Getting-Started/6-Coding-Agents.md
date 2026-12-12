# Coding Agents

Kool ships two agent skills, a short set of rules and a remote MCP server, so a coding agent (Claude Code, Cursor, OpenAI Codex, GitHub Copilot, or any agent that reads `AGENTS.md`) knows how to use **kool** and deploy to Kool Cloud without guessing:

- **`kool-cloud-deploy`**: how to write `kool.cloud.yml`, a production `Dockerfile` and a `.dockerignore`, deploy headless with `kool cloud deploy`, read a failure and verify the app. It has one reference per stack (Laravel, Laravel Octane, static HTML, Vite/React SPA, Next.js, Node APIs).
- **`kool-cli`**: local Docker work with `kool start`, `kool exec`, `kool logs` and `kool run`, plus the `kool cloud` commands (deploy, logs, exec, destroy), with what to do for each deploy error code.
- **The Kool rules**: a short section, meant for `AGENTS.md`, `CLAUDE.md` and the like, with the rules an agent should follow on every task.
- **The Kool MCP server** at `https://kool.dev/mcp`: your agent lists your environments, explains a failed deploy, reads deploy logs and re-deploys a past deploy, in the team you approve. See [Connect your agent with MCP](https://kool.dev/docs/mcp).

## Install them with `kool agents install`

Run it from your project's root:

```bash
kool agents install
```

In a terminal, it asks which agents to set up and pre-selects the ones it finds in the project (`.claude`, `.cursor`, `.codex`, `AGENTS.md`, `.github/copilot-instructions.md`...). To skip the question, name the agents:

```bash
kool agents install --agent claude
kool agents install --agent claude,cursor
kool agents install --all
```

| Agent | `--agent` | Project files | With `--global` (under your home directory) |
|---|---|---|---|
| Claude Code | `claude` | `.claude/skills/<skill>/`, a section in `CLAUDE.md` | `~/.claude/skills/<skill>/`, a section in `~/.claude/CLAUDE.md` |
| Cursor | `cursor` | `.cursor/skills/<skill>/`, `.cursor/rules/kool.mdc` | `~/.cursor/skills/<skill>/` (Cursor keeps user rules in its settings) |
| OpenAI Codex | `codex` | `.agents/skills/<skill>/`, a section in `AGENTS.md` | `~/.agents/skills/<skill>/`, a section in `$CODEX_HOME/AGENTS.md` (`~/.codex/AGENTS.md` by default) |
| GitHub Copilot | `copilot` | `.github/skills/<skill>/`, a section in `.github/copilot-instructions.md` | `~/.copilot/skills/<skill>/`, a section in `~/.copilot/copilot-instructions.md` (under `$COPILOT_HOME` when set) |
| Any agent that reads `AGENTS.md` | `agents` | `.agents/skills/<skill>/`, a section in `AGENTS.md` | `~/.agents/skills/<skill>/` |

In Claude Code and Cursor, each skill is also a slash command: `/kool-cloud-deploy`.

Other flags:

- `--global` installs for your user instead of the current project.
- `--dry-run` lists the files it would write, and writes nothing.
- `--yes` installs for the agents found in the project without asking.
- `--no-mcp` leaves the MCP server out.
- `--output json` prints the result as one JSON object: the skills version, each file with its action (`create`, `update` or `unchanged`), and each agent's `mcp` entry (below).

### The Kool MCP server

`kool agents install` also registers the Kool MCP server (`https://kool.dev/mcp`, streamable HTTP) for each agent. Only the server's URL is written: your agent signs you in to kool.dev in the browser (OAuth), where you choose the team and what the agent may do. No token is written to any file.

| Agent | Project | With `--global` | Then |
|---|---|---|---|
| Claude Code | `.mcp.json` | prints `claude mcp add --transport http --scope user kool https://kool.dev/mcp` (kool doesn't edit `~/.claude.json`) | run `/mcp` in Claude Code (approve the project's `kool` server if it asks), choose **Authenticate** for `kool` |
| Cursor | `.cursor/mcp.json` | `~/.cursor/mcp.json` | sign in to `kool` from Cursor's MCP settings |
| OpenAI Codex | prints `codex mcp add kool --url https://kool.dev/mcp` | the same | run `codex mcp login kool` |
| GitHub Copilot | the project's `.mcp.json` when there is one (the Copilot CLI reads it first, and the entry is the same as Claude Code's), else `.github/mcp.json` | prints `copilot mcp add --transport http kool https://kool.dev/mcp` | sign in if the Copilot CLI asks |
| Other agents | prints the URL to add in the agent's MCP settings | the same | |

In a file it writes, **kool** adds only the `kool` server under `mcpServers` and keeps every other server and key in their order; the file is re-indented with 2 spaces. Re-running changes nothing when a `kool` server with the same URL is there, whatever else you set on it. When the file is not plain JSON (it has comments, say), is a symbolic link, or already has a `kool` server with another URL (or, for Claude Code and Copilot, one without `"type": "http"`), **kool** leaves it as it is and prints what to run or add instead, for example:

```bash
claude mcp add --transport http kool https://kool.dev/mcp
```

With `--output json`, each agent has an `mcp` object: `server`, `url`, `path` (the file, when there is one), `action` (`create`, `update`, `unchanged`, `skipped`, or `manual` when there is a command to run instead), `command`, `reason` and `sign_in`.

For CI, where nobody can sign in in a browser, see the API token option in [Connect your agent with MCP](https://kool.dev/docs/mcp).

### Re-running and updating

Run the same command again to update. Each skill's files are rewritten from kool.dev. The rules go between `<!-- kool:begin -->` and `<!-- kool:end -->` markers, and only that section is replaced: anything else you wrote in `AGENTS.md`, `CLAUDE.md` or `copilot-instructions.md` stays as it is. Re-running with nothing new changes no file. `.cursor/rules/kool.mdc` belongs to **kool** and is rewritten whole.

Commit the files to share them with your team.

### For coding agents

`kool agents install` never prompts without a terminal. Without `--agent`, `--all` or `--yes`, it fails and lists the options. An agent should run it with its own ID:

```bash
kool agents install --agent claude --output json
```

## Kool Cloud commands without a terminal

Every `kool cloud` command takes `--json` (the same as `--output json`): the result is one line of JSON on stdout, progress goes to stderr, and a failure is one JSON object on stderr, with `error` and, when known, `code`, `hint`, `docs_url` and `logs_url`. `kool cloud logs` and `kool cloud exec` stream the container's output as it is; only their failures are JSON.

Nothing asks a question without a terminal:

- `kool cloud setup` takes its flags (`--service`, `--public`, `--port <service>=<port>`, `--create-dockerfile`, `--dry-run`), and a default for everything else: every service that builds or names an image, `app` (or the first service that exposes a port) as the public one, and each service's first port. `--yes` does the same in a terminal.
- `kool preset` and `kool create` take each question's default; `--answer REF=value` answers one, and a question without a default fails, naming the `--answer` to pass. `--no-interaction` requires every answer.

When Kool Cloud needs a newer CLI, it answers HTTP 426, and the CLI prints the version it needs and how to upgrade (`code` `cli-too-old` and `min_version` in JSON).

## `kool create` and `kool cloud setup` write the rules

A project made with `kool create`, or set up for Kool Cloud with `kool cloud setup`, gets the Kool rules without another command:

- **`AGENTS.md`**: the rules go between the `<!-- kool:begin -->` and `<!-- kool:end -->` markers, appended after anything you wrote. A file that already has a Kool section is left as it is (updating it is `kool agents install`'s job, which fetches the latest rules).
- **`CLAUDE.md`**: Claude Code reads `CLAUDE.md`, not `AGENTS.md`, so it gets a marked section with `@AGENTS.md`, Claude Code's import. It is created when missing, and left alone when it already imports `AGENTS.md`, already has a Kool section (from `kool agents install --agent claude`), or is a symbolic link (to `AGENTS.md`, say).

The rules are the ones built into your **kool** binary, so they match its commands, and nothing is downloaded. The command prints one line with the files it wrote; the section is never added twice, and `AGENTS.md` is never written through a symbolic link. If a file can't be written (a symbolic link, a begin marker without an end marker), the command only warns, and writes neither file. Pass `--no-agents-md` to skip both files.

For the skills too, or for other agents' files, run `kool agents install`.

## Where the skills come from

kool.dev serves the skills and the rules, and `kool agents install` downloads them from there:

| URL | What |
|---|---|
| `https://kool.dev/skills.json` | The index: the skills version, each skill and its files, with a SHA-256 checksum per file |
| `https://kool.dev/skills/<skill>/SKILL.md` | A skill, and its reference files under the same folder |
| `https://kool.dev/agents/AGENTS.kool.md` | The rules section |

You can also point an agent straight at `https://kool.dev/skills/kool-cloud-deploy/SKILL.md`.

The source lives in this repository, in [`skills/`](https://github.com/kool-dev/kool/tree/main/skills) and [`templates/agents/AGENTS.kool.md`](https://github.com/kool-dev/kool/blob/main/templates/agents/AGENTS.kool.md). kool.dev publishes them from a **kool** release tag, the same way it publishes these docs, and the index's `version` names that tag. Changes merged here reach kool.dev with the next release.

`kool agents install` checks every file against the index's checksum, only downloads files (and follows redirects) on the same site as the index, and never writes through a symbolic link inside the project or home directory. To use another site (for example, to test changes), set `KOOL_AGENTS_URL` to its base URL; the MCP server registered is then `<that URL>/mcp`.
