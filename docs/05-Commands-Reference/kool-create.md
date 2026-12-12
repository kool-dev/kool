## kool create

Create a new project using a preset

### Synopsis

Create a new project using the specified PRESET in a directory named FOLDER.

Questions asked by the preset can be answered beforehand with --answer REF=value,
where REF is the question ref (or the question text when it has no ref). Options
can be given by value or label, and multiple choices are comma separated. Without
a terminal, or with --yes, a question without an answer takes its default (and
fails if it has none, naming the --answer to pass). With --no-interaction alone,
every question needs an answer.

The new project gets the Kool rules for coding agents: a section between
kool:begin and kool:end markers in AGENTS.md, which Claude Code, Codex, Cursor
and GitHub Copilot read, and an @AGENTS.md import in a CLAUDE.md the preset
wrote (Claude Code reads AGENTS.md only when there is no CLAUDE.md). Nothing
outside the marked sections changes. Skip them with --no-agents-md.

```
kool create PRESET FOLDER
```

### Options

```
  -a, --answer stringArray   Answer to a preset question as REF=value (repeatable; comma separate multiple choices)
  -h, --help                 help for create
      --no-agents-md         Don't write the Kool rules for coding agents (a section in AGENTS.md, and an @AGENTS.md import in an existing CLAUDE.md)
  -n, --no-interaction       Fail on any preset question without an answer instead of prompting
  -y, --yes                  Don't ask: take each question's default answer (a question without a default still needs --answer)
```

### Options inherited from parent commands

```
      --output string        Output format: json (machine-readable). For 'kool run', place before the script name.
      --verbose              Increases output verbosity
  -w, --working_dir string   Changes the working directory for the command
```

### SEE ALSO

* [kool](kool)	 - Cloud native environments made easy

