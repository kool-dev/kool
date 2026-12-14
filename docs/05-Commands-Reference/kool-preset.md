## kool preset

Install configuration files customized for Kool in the current directory

### Synopsis

Initialize a project using the specified [PRESET] by installing configuration
files customized for Kool in the current working directory. If no [PRESET] is provided,
an interactive wizard will present the available options.

Questions asked by the preset can be answered beforehand with --answer REF=value,
where REF is the question ref (or the question text when it has no ref). Options
can be given by value or label, and multiple choices are comma separated. Without
a terminal, or with --yes, a question without an answer takes its default
(and fails if it has none, naming the --answer to pass). With --no-interaction
alone, every question needs an answer.

```
kool preset [PRESET]
```

### Options

```
  -a, --answer stringArray   Answer to a preset question as REF=value (repeatable; comma separate multiple choices)
  -h, --help                 help for preset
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

