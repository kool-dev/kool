# Coding Agents

Kool ships two agent skills and a short set of rules, so a coding agent (Claude Code, Cursor, OpenAI Codex, GitHub Copilot, or any agent that reads `AGENTS.md`) knows how to use **kool** and deploy to Kool Cloud without guessing:

- **`kool-cloud-deploy`**: how to write `kool.cloud.yml`, a production `Dockerfile` and a `.dockerignore`, deploy headless with `kool cloud deploy`, read a failure and verify the app. It has one reference per stack (Laravel, static HTML, Vite/React SPA, Next.js, Node APIs).
- **`kool-cli`**: local Docker work with `kool start`, `kool exec`, `kool logs` and `kool run`.
- **The Kool rules**: a short section, meant for `AGENTS.md`, `CLAUDE.md` and the like, with the rules an agent should follow on every task.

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
- `--output json` prints the result as one JSON object: the skills version, and each file with its action (`create`, `update` or `unchanged`).

### Re-running and updating

Run the same command again to update. Each skill's files are rewritten from kool.dev. The rules go between `<!-- kool:begin -->` and `<!-- kool:end -->` markers, and only that section is replaced: anything else you wrote in `AGENTS.md`, `CLAUDE.md` or `copilot-instructions.md` stays as it is. Re-running with nothing new changes no file. `.cursor/rules/kool.mdc` belongs to **kool** and is rewritten whole.

Commit the files to share them with your team.

### For coding agents

`kool agents install` never prompts without a terminal. Without `--agent`, `--all` or `--yes`, it fails and lists the options. An agent should run it with its own ID:

```bash
kool agents install --agent claude --output json
```

## Where the skills come from

kool.dev serves the skills and the rules, and `kool agents install` downloads them from there:

| URL | What |
|---|---|
| `https://kool.dev/skills.json` | The index: the skills version, each skill and its files, with a SHA-256 checksum per file |
| `https://kool.dev/skills/<skill>/SKILL.md` | A skill, and its reference files under the same folder |
| `https://kool.dev/agents/AGENTS.kool.md` | The rules section |

You can also point an agent straight at `https://kool.dev/skills/kool-cloud-deploy/SKILL.md`.

The source lives in this repository, in [`skills/`](https://github.com/kool-dev/kool/tree/main/skills) and [`templates/agents/AGENTS.kool.md`](https://github.com/kool-dev/kool/blob/main/templates/agents/AGENTS.kool.md). kool.dev publishes them from a **kool** release tag, the same way it publishes these docs, and the index's `version` names that tag. Changes merged here reach kool.dev with the next release.

`kool agents install` checks every file against the index's checksum, only downloads files (and follows redirects) on the same site as the index, and never writes through a symbolic link inside the project or home directory. To use another site (for example, to test changes), set `KOOL_AGENTS_URL` to its base URL.
