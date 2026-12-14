# Coding Agents

Kool ships two agent skills, a short set of rules and a remote MCP server, so a coding agent (Claude Code, Cursor, OpenAI Codex, GitHub Copilot, or any agent that reads `AGENTS.md`) knows how to use **kool** and deploy to Kool Cloud without guessing:

- **`kool-cloud-deploy`**: how to write `kool.cloud.yml`, a production `Dockerfile` and a `.dockerignore`, deploy headless with `kool cloud deploy`, read a failure and verify the app. It has one reference per stack (Laravel, Laravel Octane, static HTML, Vite/React SPA, Next.js, Node APIs).
- **`kool-cli`**: local Docker work with `kool start`, `kool exec`, `kool logs` and `kool run`, plus the `kool cloud` commands (deploy, logs, exec, destroy), with what to do for each deploy error code.
- **The Kool rules**: a short section for `AGENTS.md`, with the rules an agent should follow on every task.
- **The Kool MCP server** at `https://kool.dev/mcp`: your agent lists your environments, explains a failed deploy, reads deploy logs and re-deploys a past deploy, in the team you approve. See [Connect your agent with MCP](https://kool.dev/docs/mcp).

## Install them with `kool agents install`

Run it anywhere in your project:

```bash
kool agents install
```

It works from the project's root: the git root, or the nearest folder with a `kool.yml` or `docker-compose.yml`. It refuses to treat your home directory as a project (use `--global` for that).

### What it writes, and what it never touches

**kool** never replaces a file of yours. It adds or updates only its own section, between `<!-- kool:begin -->` and `<!-- kool:end -->` markers, and its own skill files.

- **The rules go into `AGENTS.md`**, one marked section, appended after your content (or updated in place). Claude Code (2.1.277 and later), OpenAI Codex, Cursor and GitHub Copilot all read `AGENTS.md`, so one file serves every agent.
- **Claude Code** reads `AGENTS.md` only when the project has no `CLAUDE.md`. If the project has a `CLAUDE.md` (or `.claude/CLAUDE.md`) that does not import `AGENTS.md` yet, **kool** adds a marked section to it holding the import `@AGENTS.md`. A `CLAUDE.md` that is a symbolic link to `AGENTS.md` is left as it is (Claude Code then reads the file once).
- **kool never creates** `CLAUDE.md`, Cursor rules (`.cursor/rules/`) or `.github/copilot-instructions.md`.
- **The skills** go where each chosen agent reads skills (below), with a `.kool-skills.json` next to them listing the files **kool** wrote and their checksums. A later install removes the files a new skills version drops, but never a file you changed, nor one **kool** didn't write.
- **A file kool must not change** is left alone and reported with the reason: a symbolic link, a read-only file, a Kool section with a begin marker and no end marker. The rest of the install goes on, and the summary (and `--output json`) lists what was done and what was skipped.

Line endings are kept (a CRLF file stays CRLF), and a file with several hard links is written in place.

| Agent | `--agent` | Skills in the project | With `--global` (under your home directory) |
|---|---|---|---|
| Claude Code | `claude` | `.claude/skills/<skill>/` | `~/.claude/skills/<skill>/`, a section in `~/.claude/CLAUDE.md` |
| Cursor | `cursor` | `.cursor/skills/<skill>/` | `~/.cursor/skills/<skill>/` (Cursor keeps user rules in its settings) |
| OpenAI Codex | `codex` | `.agents/skills/<skill>/` | `~/.agents/skills/<skill>/`, a section in `$CODEX_HOME/AGENTS.md` (`~/.codex/AGENTS.md` by default) |
| GitHub Copilot | `copilot` | `.github/skills/<skill>/` | `~/.copilot/skills/<skill>/`, a section in `~/.copilot/copilot-instructions.md` (under `$COPILOT_HOME` when set) |
| Any agent that reads `AGENTS.md` | `agents` | `.agents/skills/<skill>/` | `~/.agents/skills/<skill>/` |

In a project, every agent gets the rules from the same `AGENTS.md` section. In Claude Code and Cursor, each skill is also a slash command: `/kool-cloud-deploy`.

### Which agents

`--agent` picks them (`--agent claude`, `--agent claude,cursor`), and `--all` takes every one. Otherwise **kool** looks at what the project has (`.claude`, `CLAUDE.md`, `.cursor`, `.codex`, `.github/copilot-instructions.md`, `AGENTS.md`...) and at the agent running it, if any.

In a terminal, it shows what it found and asks:

1. which agents to set up, with the ones it found pre-selected;
2. whether **kool** writes the files, or prints a prompt for your coding agent to merge the rules and skills into your files itself (nothing is written);
3. with the prompt, and if `claude` or `codex` is installed and chosen, whether to start it with that prompt. It starts only after you say yes.

Without a terminal, with `--yes` or with `--output json`, it never asks: it takes the agents it found, or `agents` (`AGENTS.md` and `.agents/skills/`) when it found none, writes the files, and reports everything in its summary.

For example, in a project with an `AGENTS.md` and a `CLAUDE.md` of your own, run by Claude Code:

```text
Project: /home/me/shop (the git root)
Found:
  AGENTS.md (no Kool section yet)
  CLAUDE.md (Claude Code reads it instead of AGENTS.md: kool adds an @AGENTS.md import)
Claude Code (claude):
  created      .claude/skills/kool-cli/SKILL.md
  created      .claude/skills/kool-cloud-deploy/SKILL.md
  ...
  created      .claude/skills/.kool-skills.json
  created      .mcp.json (MCP server kool)
  sign in:     run /mcp in Claude Code (approve the project's kool server if it asks), choose Authenticate for kool and sign in to kool.dev
Rules (every agent):
  updated      AGENTS.md: Kool section appended; the rest of the file is kept
  updated      CLAUDE.md: @AGENTS.md import appended, so Claude Code reads AGENTS.md; the rest of the file is kept
```

### Let your agent merge them: `kool agents prompt`

`kool agents prompt` prints the same ready-to-paste prompt, and writes nothing. It has your coding agent fetch `https://kool.dev/agents/AGENTS.kool.md` and `https://kool.dev/skills.json`, and merge them into the agent files the project already has, without removing anything, then show you the diff. `--agent` names the agents whose skill folders it should use, and `--output json` gives `{"prompt", "rules_url", "skills_index", "root", "found"}`.

```bash
kool agents prompt --agent claude | pbcopy
```

### Other flags

- `--global` installs for your user instead of the current project.
- `--dry-run` lists the files it would write, and writes nothing.
- `--yes` installs for the agents found in the project without asking.
- `--no-mcp` leaves the MCP server out.
- `--output json` prints the result as one JSON object on stdout: `status`, the skills `version` and `index`, `scope`, `root`, `dry_run`, `found` (each agent file found: `path`, `agent`, `link_to`, `note`), `agents` (for each: its `files`, each with `path`, `kind`, `action` (`create`, `update`, `unchanged`, `remove` or `skipped`) and `detail`, and its `mcp` entry, below) and `notes`. If something fails halfway, the JSON still lists what was done, with `status` `failed` and the `error`.

### The Kool MCP server

`kool agents install` also registers the Kool MCP server (`https://kool.dev/mcp`, streamable HTTP) for each agent. Only the server's URL is written: your agent signs you in to kool.dev in the browser (OAuth), where you choose the team and what the agent may do. No token is written to any file.

| Agent | Project | With `--global` | Then |
|---|---|---|---|
| Claude Code | `.mcp.json` | prints `claude mcp add --transport http --scope user kool https://kool.dev/mcp` (kool doesn't edit `~/.claude.json`) | run `/mcp` in Claude Code (approve the project's `kool` server if it asks), choose **Authenticate** for `kool` |
| Cursor | `.cursor/mcp.json` | `~/.cursor/mcp.json` | sign in to `kool` from Cursor's MCP settings |
| OpenAI Codex | prints `codex mcp add kool --url https://kool.dev/mcp` | the same | run `codex mcp login kool` |
| GitHub Copilot | the project's `.mcp.json` when there is one (the Copilot CLI reads it first, and the entry is the same as Claude Code's), else `.github/mcp.json` | prints `copilot mcp add --transport http kool https://kool.dev/mcp` | sign in if the Copilot CLI asks |
| Other agents | prints the URL to add in the agent's MCP settings | the same | |

In a file it writes, **kool** inserts only the `kool` server, under `mcpServers`, and keeps every other byte of the file: other servers and keys and their order, the indentation (spaces or tabs), the line endings, and a one-line layout. A Copilot config that keeps its servers at the top level, without `mcpServers`, gets `kool` at the top level too (from `--agent copilot`); Claude Code doesn't read that format, so for `claude` such a file is left alone. Re-running changes nothing when a `kool` server with the same URL is there, whatever else you set on it. When the file is not plain JSON (it has comments, say), is a symbolic link or read-only, or already has a `kool` server with another URL (or, for Claude Code and Copilot, one without `"type": "http"`), **kool** leaves it as it is and prints what to run or add instead, for example:

```bash
claude mcp add --transport http kool https://kool.dev/mcp
```

With `--output json`, each agent has an `mcp` object: `server`, `url`, `path` (the file, when there is one), `action` (`create`, `update`, `unchanged`, `skipped`, or `manual` when there is a command to run instead), `command`, `reason` and `sign_in`.

For CI, where nobody can sign in in a browser, see the API token option in [Connect your agent with MCP](https://kool.dev/docs/mcp).

### Re-running and updating

Run the same command again to update. The skill files are rewritten from kool.dev, and files a new version drops are removed when you haven't changed them. In `AGENTS.md` and `CLAUDE.md`, only the Kool section is replaced: anything else you wrote stays as it is. Re-running with nothing new changes no file.

Commit the files to share them with your team.

### For coding agents

`kool agents install` never prompts without a terminal. An agent should run it with its own ID, and can check first with `--dry-run`:

```bash
kool agents install --agent claude --dry-run --output json
kool agents install --agent claude --output json
```

To merge the rules into the project's own files instead, an agent reads `kool agents prompt`.

## Kool Cloud commands without a terminal

Every `kool cloud` command takes `--json` (the same as `--output json`): the result is one line of JSON on stdout, progress goes to stderr, and a failure is one JSON object on stderr, with `error` and, when known, `code`, `hint`, `docs_url` and `logs_url`. `kool cloud logs` and `kool cloud exec` stream the container's output as it is; only their failures are JSON.

Nothing asks a question without a terminal:

- `kool cloud setup` takes its flags (`--service`, `--public`, `--port <service>=<port>`, `--create-dockerfile`, `--dry-run`), and a default for everything else: every service that builds or names an image, `app` (or the first service that exposes a port) as the public one, and each service's first port. `--yes` does the same in a terminal.
- `kool preset` and `kool create` take each question's default; `--answer REF=value` answers one, and a question without a default fails, naming the `--answer` to pass. `--no-interaction` requires every answer.

When Kool Cloud needs a newer CLI, it answers HTTP 426, and the CLI prints the version it needs and how to upgrade (`code` `cli-too-old` and `min_version` in JSON). In a JSON error, `http_status` is a number.

`kool cloud setup` writes `deploy: false` for each compose service you leave out with `--service`, since Kool Cloud deploys every docker-compose service otherwise, and notes which databases and caches are left out or deployed without a disk. `--create-dockerfile` writes one Dockerfile, for the app service (the one that mounts the project folder, else the public one, else `app`), and tells you what to do for the other services that run your code.

## `kool create` and `kool cloud setup` write the rules

A project made with `kool create`, or set up for Kool Cloud with `kool cloud setup`, gets the Kool rules without another command, under the same rules as `kool agents install`:

- **`AGENTS.md`** gets the Kool section, appended after anything you wrote (and created when missing). A file that already has a Kool section is left as it is: updating it is `kool agents install`'s job, which fetches the latest rules.
- **`CLAUDE.md`**, when the project has one that doesn't import `AGENTS.md`, gets the marked `@AGENTS.md` import. It is never created.

The rules are the ones built into your **kool** binary, so they match its commands, and nothing is downloaded. The command prints one line with the files it wrote. A file it must not change (a symbolic link, a read-only file, a broken Kool section) is left alone with a warning that points to `kool agents prompt`; the setup itself goes on. Pass `--no-agents-md` to skip this.

For the skills too, run `kool agents install`.

## Where the skills come from

kool.dev serves the skills and the rules, and `kool agents install` downloads them from there:

| URL | What |
|---|---|
| `https://kool.dev/skills.json` | The index: the skills version, each skill and its files, with a SHA-256 checksum per file |
| `https://kool.dev/skills/<skill>/SKILL.md` | A skill, and its reference files under the same folder |
| `https://kool.dev/agents/AGENTS.kool.md` | The rules section |

You can also point an agent straight at `https://kool.dev/skills/kool-cloud-deploy/SKILL.md`.

The source lives in this repository, in [`skills/`](https://github.com/kool-dev/kool/tree/main/skills) and [`templates/agents/AGENTS.kool.md`](https://github.com/kool-dev/kool/blob/main/templates/agents/AGENTS.kool.md). kool.dev publishes them from a **kool** release tag, the same way it publishes these docs, and the index's `version` names that tag. Changes merged here reach kool.dev with the next release.

`kool agents install` checks every file against the index's checksum, only downloads files (and follows redirects) on the same site as the index, and never writes through a symbolic link inside the project or home directory. It refuses an index whose file paths can't be written safely on every system (`..`, absolute paths, duplicates, names that differ only in case, Windows reserved names such as `CON` or `aux.md`).

To use another site (for example, to test changes), export `KOOL_AGENTS_URL` with its base URL in your shell; the MCP server registered is then `<that URL>/mcp`. It must be `https`, or `http` to `localhost`, `127.0.0.1` or `::1`, and **kool** prints which site it uses. `KOOL_AGENTS_URL` and `KOOL_API_URL` are read only from the shell's environment: a value in a project's `.env` file is ignored, with a warning, so a cloned repository can't send your downloads, or your `KOOL_API_TOKEN`, to another site. With `--global`, `CODEX_HOME` and `COPILOT_HOME` are read the same way, and only as absolute paths.
