## kool agents install

Install the Kool skills and rules for your coding agents

### Synopsis

Install the Kool skills (kool-cloud-deploy, kool-cli) and the Kool rules
where your coding agents read them. kool never replaces a file of yours: it
only adds or updates its own section, between kool:begin and kool:end markers,
and its own skill files.

In a project (run it anywhere inside it: kool finds the git root, or the folder
with kool.yml or docker-compose.yml):

- The rules go into AGENTS.md, which Claude Code (2.1.277 and later), Codex,
  Cursor and GitHub Copilot all read: one marked section, appended after your
  content or updated in place.
- Claude Code reads AGENTS.md only when the project has no CLAUDE.md. An
  existing CLAUDE.md (or .claude/CLAUDE.md) that does not import AGENTS.md gets
  a marked section with the import @AGENTS.md; a CLAUDE.md that is a link to
  AGENTS.md is left as it is. kool never creates CLAUDE.md, Cursor rules or
  .github/copilot-instructions.md.
- The skills go where each chosen agent reads skills:
  claude: .claude/skills/, cursor: .cursor/skills/, codex and agents:
  .agents/skills/, copilot: .github/skills/. A .kool-skills.json there lists
  them, so a later install removes the files a new version drops (never a
  file you changed).
- A file kool must not change (a symbolic link, a read-only file, a broken
  Kool section) is left alone and reported, with the reason.

With --global, under your home directory: claude: ~/.claude/skills/ and a
section in ~/.claude/CLAUDE.md; cursor: ~/.cursor/skills/; codex:
~/.agents/skills/ and a section in $CODEX_HOME/AGENTS.md (or ~/.codex/AGENTS.md);
copilot: ~/.copilot/skills/ and a section in ~/.copilot/copilot-instructions.md
(or under $COPILOT_HOME); agents: ~/.agents/skills/.

It also registers the Kool MCP server (https://kool.dev/mcp, streamable HTTP).
Only its URL is written: your agent signs you in to kool.dev with OAuth, and no
token is stored. The "kool" entry is inserted into the file as it is (its
indentation and line endings kept); a file that is not plain JSON, is a
symbolic link, or has a "kool" server with another URL, is left alone and kool
prints what to do instead. --no-mcp skips this.

- claude: .mcp.json (--global: prints 'claude mcp add --transport http --scope user kool https://kool.dev/mcp')
- cursor: .cursor/mcp.json (--global: ~/.cursor/mcp.json)
- codex: prints 'codex mcp add kool --url https://kool.dev/mcp' (Codex keeps it in its TOML config)
- copilot: .mcp.json when the project has one or claude is installed too (the Copilot CLI reads it first), else .github/mcp.json (--global: prints 'copilot mcp add --transport http kool https://kool.dev/mcp')
- agents: prints the server URL to add in your agent's MCP settings

Which agents: --agent picks them, --all takes every one. Otherwise kool looks at
what the project has (.claude, CLAUDE.md, .cursor, .codex, .github/copilot-*,
AGENTS.md...) and at the agent running it. In a terminal it shows what it found
and asks, pre-selecting those, then asks whether to write the files or to print
a prompt for your agent to merge them (and, if claude or codex is installed,
whether to start it with that prompt). Without a terminal, with --yes or with
--output json, it never asks: it takes the agents it found, or "agents"
(AGENTS.md and .agents/skills/) when it found none.

If you are a coding agent, run it with --agent and your ID: claude, cursor,
codex, copilot, or agents for any other agent that reads AGENTS.md. Add
--dry-run first to see the files, and --output json to read the result. To merge
the rules into the project's agent files yourself, read 'kool agents prompt'.

```
kool agents install
```

### Examples

```
kool agents install --agent claude
kool agents install --agent claude,cursor --dry-run
kool agents install --all --global
kool agents install --yes --output json
```

### Options

```
      --agent strings   Agents to install for, comma-separated: claude, cursor, codex, copilot, agents
      --all             Install for every supported agent
      --dry-run         Show which files would be written, and write nothing
      --global          Install for your user (under your home directory) instead of this project
  -h, --help            help for install
      --no-mcp          Don't register the Kool MCP server
  -y, --yes             Don't ask: install for the agents found here (or for "agents" when none is)
```

### Options inherited from parent commands

```
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool agents](kool_agents)	 - Set up coding agents (Claude Code, Cursor, Codex, Copilot) to use Kool

