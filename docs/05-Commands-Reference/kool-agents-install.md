## kool agents install

Install the Kool skills and rules for your coding agents

### Synopsis

Install the Kool skills (kool-cloud-deploy, kool-cli) and the Kool rules
where each coding agent reads them. Re-running updates them in place: the skill
files are rewritten, and the rules go between the kool:begin and kool:end
markers, so the rest of the file is left as it is.

If you are a coding agent, run it with --agent and your ID, never without flags:

- Claude Code: kool agents install --agent claude
- Cursor: kool agents install --agent cursor
- OpenAI Codex: kool agents install --agent codex
- GitHub Copilot: kool agents install --agent copilot
- Any other agent that reads AGENTS.md: kool agents install --agent agents

Add --dry-run first to see the files, and --output json to read the result.

Where each agent's files go, in the project (with --global, under your home directory):

- claude: .claude/skills/, a section in CLAUDE.md (--global: ~/.claude/skills/, ~/.claude/CLAUDE.md)
- cursor: .cursor/skills/, .cursor/rules/kool.mdc (--global: ~/.cursor/skills/ only)
- codex: .agents/skills/, a section in AGENTS.md (--global: ~/.agents/skills/, $CODEX_HOME/AGENTS.md or ~/.codex/AGENTS.md)
- copilot: .github/skills/, a section in .github/copilot-instructions.md (--global: ~/.copilot/skills/, ~/.copilot/copilot-instructions.md, or under $COPILOT_HOME)
- agents: .agents/skills/, a section in AGENTS.md (--global: ~/.agents/skills/ only)

Claude Code and Cursor also offer each skill as a slash command (/kool-cloud-deploy).

It also registers the Kool MCP server (https://kool.dev/mcp, streamable HTTP).
Only its URL is written: your agent signs you in to kool.dev with OAuth, and no
token is stored. Other servers and keys in the file are kept, in order (the file
is re-indented with 2 spaces); a file that is not plain JSON, is a symbolic link,
or has a "kool" server with another URL, is left alone and kool prints what to
do instead. --no-mcp skips this.

- claude: .mcp.json (--global: prints 'claude mcp add --transport http --scope user kool https://kool.dev/mcp')
- cursor: .cursor/mcp.json (--global: ~/.cursor/mcp.json)
- codex: prints 'codex mcp add kool --url https://kool.dev/mcp' (Codex keeps it in its TOML config)
- copilot: .mcp.json when the project has one (the Copilot CLI reads it first), else .github/mcp.json (--global: prints 'copilot mcp add --transport http kool https://kool.dev/mcp')
- agents: prints the server URL to add in your agent's MCP settings

Without --agent or --all, kool asks which agents to set up in a terminal,
pre-selecting the ones it finds (.claude, .cursor, .codex, AGENTS.md...);
--yes takes the ones it finds without asking. Without a terminal it never asks:
it fails and lists these options.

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
  -y, --yes             Without --agent or --all, install for the agents found here without asking
```

### Options inherited from parent commands

```
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool agents](kool_agents)	 - Set up coding agents (Claude Code, Cursor, Codex, Copilot) to use Kool

