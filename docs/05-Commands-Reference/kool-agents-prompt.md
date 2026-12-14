## kool agents prompt

Print a prompt for your coding agent to merge the Kool rules and skills into your agent files

### Synopsis

Print a ready-to-paste prompt that has your coding agent fetch the Kool rules
(AGENTS.kool.md) and skills (skills.json) and merge them into the project's
existing agent files, without removing anything: the alternative to kool agents
install when you'd rather your agent fit them in. It writes nothing.

The prompt names the agent files the project already has. --agent names the
agents whose skill folders it should use. With --output json the result is
{"prompt", "rules_url", "skills_index", "root", "found"}.

```
kool agents prompt
```

### Examples

```
kool agents prompt
kool agents prompt --agent claude | pbcopy
kool agents prompt --output json
```

### Options

```
      --agent strings   Agents whose skill folders the prompt names, comma-separated: claude, cursor, codex, copilot, agents
  -h, --help            help for prompt
```

### Options inherited from parent commands

```
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool agents](kool_agents)	 - Set up coding agents (Claude Code, Cursor, Codex, Copilot) to use Kool

