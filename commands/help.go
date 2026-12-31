package commands

import (
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"strings"

	"github.com/mattn/go-runewidth"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Command groups of kool --help, in the order a project goes through them
const (
	groupStart   = "start"
	groupDevelop = "develop"
	groupDeploy  = "deploy"
	groupCLI     = "cli"
)

// rootGroups puts each kool command in its group of kool --help
var rootGroups = map[string]string{
	"create":      groupStart,
	"preset":      groupStart,
	"recipe":      groupStart,
	"agents":      groupStart,
	"workspace":   groupDevelop,
	"mcp":         groupCLI,
	"guide":       groupCLI,
	"skill":       groupCLI,
	"start":       groupDevelop,
	"stop":        groupDevelop,
	"restart":     groupDevelop,
	"status":      groupDevelop,
	"logs":        groupDevelop,
	"exec":        groupDevelop,
	"run":         groupDevelop,
	"docker":      groupDevelop,
	"share":       groupDevelop,
	"proxy":       groupDevelop,
	"cloud":       groupDeploy,
	"info":        groupCLI,
	"self-update": groupCLI,
	"completion":  groupCLI,
}

// annotationEnv lists, in a command's Annotations, the environment
// variables its help explains: one "NAME<TAB>description" per line
const annotationEnv = "kool:env"

const (
	// docsURL is kool's documentation
	docsURL = "https://kool.dev/docs"
	// commandDocsURL is where docs.go's reference page of every command is
	// published, named after its path ("kool-cloud-deploy")
	commandDocsURL = "https://kool.dev/docs/commands-reference/"

	// helpMaxWidth caps how wide help text gets on a wide terminal
	helpMaxWidth = 100
	// helpMinWidth is the narrowest width help is laid out for
	helpMinWidth = 40
	// synopsisMaxWidth caps the column of command synopses: a longer one
	// puts its description on the next line
	synopsisMaxWidth = 24
)

// addRootGroups registers the groups of kool --help on the root command
func addRootGroups(root *cobra.Command) {
	root.AddGroup(
		&cobra.Group{ID: groupStart, Title: "Start a project"},
		&cobra.Group{ID: groupDevelop, Title: "Develop locally"},
		&cobra.Group{ID: groupDeploy, Title: "Deploy"},
		&cobra.Group{ID: groupCLI, Title: "Kool CLI"},
	)
	root.SetHelpCommandGroupID(groupCLI)
}

// groupRootCommands puts every known command of root in its group
func groupRootCommands(root *cobra.Command) {
	for _, cmd := range root.Commands() {
		if group, known := rootGroups[cmd.Name()]; known && cmd.GroupID == "" {
			cmd.GroupID = group
		}
	}
}

// setupHelp makes root, and every command under it, print kool's help and
// usage
func setupHelp(root *cobra.Command) {
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		printHelp(cmd)
	})

	root.SetUsageFunc(func(cmd *cobra.Command) error {
		renderUsage(cmd, cmd.OutOrStderr())
		return nil
	})

	// a usage error is printed by main with the error, how to call the
	// command and where its help is (usageError), never by cobra before it
	root.SilenceUsage = true
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return newUsageError(cmd, err)
	})
}

// usageError is an error in how a command was called: an unknown flag, a
// wrong number of arguments, an unknown subcommand. Its message is the
// error's own, so the JSON error object is too; its text form adds how to
// call the command and where its help is.
type usageError struct {
	err   error
	usage string
	help  string
}

func newUsageError(cmd *cobra.Command, err error) error {
	var known *usageError
	if err == nil || errors.As(err, &known) {
		return err
	}

	return &usageError{err: err, usage: usageLine(cmd), help: cmd.CommandPath() + " --help"}
}

func (e *usageError) Error() string { return e.err.Error() }

func (e *usageError) Unwrap() error { return e.err }

// TextDetails tells how to call the command and where its help is
func (e *usageError) TextDetails() []shell.ErrorDetail {
	return []shell.ErrorDetail{
		{Label: "Usage", Value: e.usage},
		{Label: "Help", Value: e.help, Copyable: true},
	}
}

// executeRoot runs root with args, as cobra's Execute does, and makes an
// error in how a command was called a usageError: one cobra returned
// before the pre-run hooks, which silence usage once they run. A usage
// error under --json (or --output json, or KOOL_OUTPUT=json) sets the JSON
// output mode, which the pre-run hooks did not get to, so main prints it as
// the JSON error object; --output text wins over KOOL_OUTPUT=json, as in
// the pre-run.
func executeRoot(root *cobra.Command, args []string) error {
	cmd, err := root.ExecuteC()
	if err == nil {
		return nil
	}

	if cmd != nil && cmd != root && !cmd.SilenceUsage {
		err = newUsageError(cmd, err)
	}

	var usage *usageError
	if cmd != nil && errors.As(err, &usage) {
		env := environment.NewEnvStorage()
		if asked, json := outputAsked(cmd, args); asked {
			if json {
				env.Set("KOOL_OUTPUT", "json")
			} else {
				env.Set("KOOL_OUTPUT", "text")
			}
		}
	}

	return err
}

// annotationFlagsStopAtArg marks a command whose flags end at its first
// argument: what follows is the command it runs, with flags of its own
const annotationFlagsStopAtArg = "kool:flags-stop-at-arg"

// stopFlagsAtFirstArg makes cmd's flags end at its first argument (kool run
// SCRIPT, kool exec SERVICE COMMAND), and says so for outputAsked
func stopFlagsAtFirstArg(cmd *cobra.Command) {
	cmd.Flags().SetInterspersed(false)

	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[annotationFlagsStopAtArg] = "true"
}

// outputAsked reads the output mode asked for by a command that failed to
// parse its flags or arguments. cobra stops at the first bad flag, so the
// arguments are read again, with every flag of the command known as cobra
// knows it (a --container or --token takes the next argument, even one
// such as --json) and unknown ones skipped, the last value of a flag
// winning, as the pre-run would take them: --json, else --output. asked is
// false when neither was given: KOOL_OUTPUT then decides, as it is.
func outputAsked(cmd *cobra.Command, args []string) (asked, json bool) {
	flags := pflag.NewFlagSet("output", pflag.ContinueOnError)
	flags.ParseErrorsAllowlist.UnknownFlags = true
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}

	var jsonFlag bool
	copyFlag := func(flag *pflag.Flag) {
		switch {
		case flags.Lookup(flag.Name) != nil:
		case flag.Name == "json" && flag.Value.Type() == "bool":
			flags.BoolVarP(&jsonFlag, flag.Name, flag.Shorthand, false, "")
		default:
			flags.AddFlag(&pflag.Flag{Name: flag.Name, Shorthand: flag.Shorthand, NoOptDefVal: flag.NoOptDefVal, Value: &recoveredValue{}})
		}
	}
	cmd.Flags().VisitAll(copyFlag)
	cmd.InheritedFlags().VisitAll(copyFlag)

	// a later error (--json=invalid) keeps what was read before it
	_ = flags.Parse(flagArgs(cmd, args))

	switch output := flags.Lookup("output"); {
	case flags.Changed("json") && jsonFlag:
		return true, true
	case output != nil && flags.Changed("output"):
		return true, strings.EqualFold(output.Value.String(), "json")
	}

	return false, false
}

// recoveredValue is a flag value outputAsked takes as it is
type recoveredValue struct {
	value string
}

func (v *recoveredValue) String() string { return v.value }

func (v *recoveredValue) Set(value string) error {
	v.value = value
	return nil
}

func (v *recoveredValue) Type() string { return "string" }

// flagArgs are the arguments that can hold cmd's flags: all of them, up to
// "--", or, for a command whose flags end at its first argument, those
// before it, its own name and its parents' skipped
func flagArgs(cmd *cobra.Command, args []string) (flags []string) {
	if cmd.Annotations[annotationFlagsStopAtArg] != "true" {
		return args
	}

	path := strings.Fields(cmd.CommandPath())[1:]
	takesValue := false

	for _, arg := range args {
		switch {
		case arg == "--":
			return
		case takesValue:
			// the value of the flag before it
			takesValue = false
		case strings.HasPrefix(arg, "-") && arg != "-":
			takesValue = flagTakesValue(cmd, arg)
		case len(path) > 0 && arg == path[0]:
			path = path[1:]
			continue
		case len(path) == 0:
			// the command's first argument: its flags end here
			return
		}

		flags = append(flags, arg)
	}

	return
}

// flagTakesValue tells whether arg is a flag of cmd given its value in the
// next argument: --container worker, -c worker, or a cluster of shorthands
// whose last one takes it (-de KEY=value)
func flagTakesValue(cmd *cobra.Command, arg string) bool {
	if name, long := strings.CutPrefix(arg, "--"); long {
		flag := cmd.Flags().Lookup(name)
		return !strings.Contains(name, "=") && flag != nil && flag.NoOptDefVal == ""
	}

	shorthands := strings.TrimPrefix(arg, "-")
	for i := 0; i < len(shorthands); i++ {
		flag := cmd.Flags().ShorthandLookup(shorthands[i : i+1])
		switch {
		case flag == nil:
			// unknown: nothing tells what it takes
			return false
		case flag.NoOptDefVal == "":
			// it takes a value: the rest of the cluster, or the next
			// argument when there is no rest
			return i == len(shorthands)-1
		}
	}

	return false
}

// helpSection is a section a command adds to its help, before LEARN MORE
type helpSection struct {
	title string
	lines []string
}

// printHelp prints the help of cmd on its output, with the sections it adds
func printHelp(cmd *cobra.Command, extra ...helpSection) {
	out := cmd.OutOrStdout()
	renderHelp(cmd, out, ui.StyleFor(out), helpWidth(out), extra...)
}

// asCommandGroup makes cmd, a command that only groups subcommands, show its
// help when run alone or as "help [COMMAND]", and refuse an argument that
// names no subcommand (with suggestions), instead of printing its help and
// exiting 0 on a typo
func asCommandGroup(cmd *cobra.Command) {
	cmd.Args = subcommandArgs
	cmd.Run = nil
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 && args[0] == "help" {
			// kool cloud help [COMMAND], as kool help [COMMAND]
			target, rest, err := cmd.Find(args[1:])
			if err != nil {
				return err
			}

			if len(rest) > 0 {
				// a name that is no subcommand: cobra's Find leaves it
				// unresolved, with no error, as the group takes arguments
				return unknownCommandError(target, rest[0])
			}

			return target.Help()
		}

		return cmd.Help()
	}
}

// subcommandArgs refuses any argument to a command group but "help": had it
// named a subcommand, cobra would have run that one
func subcommandArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 || args[0] == "help" {
		return nil
	}

	// cobra validates arguments before the pre-run hooks apply the output
	// mode: apply it here, so main prints the error as asked. JSON is the
	// JSON object on stderr; --output text overrides KOOL_OUTPUT=json, as
	// the root pre-run does.
	if jsonOutputRequested(cmd) {
		environment.NewEnvStorage().Set("KOOL_OUTPUT", "json")
	} else if output := cmd.Flags().Lookup("output"); output != nil && output.Changed {
		environment.NewEnvStorage().Set("KOOL_OUTPUT", "text")
	}

	return unknownCommandError(cmd, args[0])
}

// jsonOutputRequested tells whether cmd prints JSON, as the pre-run hooks
// will decide it: kool cloud's --json, else --output when given (so
// --output text overrides KOOL_OUTPUT=json), else KOOL_OUTPUT
func jsonOutputRequested(cmd *cobra.Command) bool {
	if flag := cmd.Flags().Lookup("json"); flag != nil && flag.Value.Type() == "bool" && flag.Value.String() == "true" {
		return true
	}

	if output := cmd.Flags().Lookup("output"); output != nil && output.Changed {
		return strings.EqualFold(output.Value.String(), "json")
	}

	return environment.NewEnvStorage().Get("KOOL_OUTPUT") == "json"
}

// unknownCommandError says name is no command of cmd, with the commands it
// most likely meant
func unknownCommandError(cmd *cobra.Command, name string) error {
	msg := fmt.Sprintf("unknown command %q for %q", name, cmd.CommandPath())

	return errors.New(msg + suggestionsText(cmd, name))
}

// suggestionsText is "Did you mean this?" and the commands of cmd close to
// name, or "" when none is
func suggestionsText(cmd *cobra.Command, name string) string {
	if cmd.SuggestionsMinimumDistance <= 0 {
		// cobra's own default, which it only sets on its way to suggest
		cmd.SuggestionsMinimumDistance = 2
	}

	suggestions := cmd.SuggestionsFor(name)
	if len(suggestions) == 0 {
		return ""
	}

	return "\n\nDid you mean this?\n\t" + strings.Join(suggestions, "\n\t")
}

// helpWidth is how wide help is laid out: the terminal's width, between
// helpMinWidth and helpMaxWidth, or 80 when out is no terminal
func helpWidth(out io.Writer) int {
	if !ui.IsTerminal(out) {
		return 80
	}

	return min(max(ui.TerminalWidth(out), helpMinWidth), helpMaxWidth)
}

// renderUsage prints what a usage error needs: how to call the command and
// where its full help is, instead of the whole help. The error itself
// follows, printed by main; cobra adds a blank line before it.
func renderUsage(cmd *cobra.Command, w io.Writer) {
	_, _ = fmt.Fprintf(w, "Usage:  %s\n", usageLine(cmd))
	_, _ = fmt.Fprintf(w, "Run '%s --help' for more.\n", cmd.CommandPath())
}

// renderHelp prints the help of cmd:
//
//	description, USAGE, a section per command group (each command with its
//	arguments, as "logs SERVICE"), FLAGS, INHERITED FLAGS, EXAMPLES,
//	ENVIRONMENT, the sections the command adds (extra) and LEARN MORE
func renderHelp(cmd *cobra.Command, w io.Writer, style ui.Style, width int, extra ...helpSection) {
	var b strings.Builder

	section := func(title string) {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(style.Bold(strings.ToUpper(title)))
		b.WriteString("\n")
	}

	if description := strings.TrimSpace(cmd.Long); description != "" {
		b.WriteString(description + "\n")
	} else if short := strings.TrimSpace(cmd.Short); short != "" {
		b.WriteString(short + "\n")
	}

	section("Usage")
	b.WriteString("  " + usageLine(cmd) + "\n")

	for _, group := range commandSections(cmd) {
		section(group.title)
		writeCommands(&b, group.commands, synopsisWidth(cmd), width)
	}

	if flags := visibleFlags(cmd.LocalFlags()); flags != nil {
		section("Flags")
		b.WriteString(flagUsages(flags, width))
	}

	if flags := visibleFlags(cmd.InheritedFlags()); flags != nil {
		section("Inherited flags")
		b.WriteString(flagUsages(flags, width))
	}

	if examples := exampleLines(cmd.Example); len(examples) > 0 {
		section("Examples")
		for _, example := range examples {
			b.WriteString("  " + example + "\n")
		}
	}

	if env := strings.TrimSpace(cmd.Annotations[annotationEnv]); env != "" {
		section("Environment")
		writeEnvironment(&b, env)
	}

	for _, added := range extra {
		if len(added.lines) == 0 {
			continue
		}

		section(added.title)
		for _, line := range added.lines {
			b.WriteString("  " + line + "\n")
		}
	}

	section("Learn more")
	if hasCommands(cmd) {
		fmt.Fprintf(&b, "  Use '%s <command> --help' for more about a command.\n", cmd.CommandPath())
	}
	fmt.Fprintf(&b, "  Docs: %s\n", commandDocs(cmd))

	_, _ = io.WriteString(w, b.String())
}

// usageLine is how cmd is called: "kool cloud <command>" for a command
// group, else its use line, with [flags] when it has some
func usageLine(cmd *cobra.Command) string {
	if hasCommands(cmd) {
		return cmd.CommandPath() + " <command> [flags]"
	}

	line := cmd.UseLine()
	if !strings.Contains(line, "[flags]") && !strings.Contains(line, "[OPTIONS]") && (visibleFlags(cmd.LocalFlags()) != nil || visibleFlags(cmd.InheritedFlags()) != nil) {
		line += " [flags]"
	}

	return line
}

// commandsSection is a titled list of commands in help
type commandsSection struct {
	title    string
	commands []*cobra.Command
}

// commandSections lists the commands of cmd that help shows, by group in
// the order the groups were added; commands of no group come last
func commandSections(cmd *cobra.Command) (sections []commandsSection) {
	if !hasCommands(cmd) {
		return
	}

	for _, group := range cmd.Groups() {
		section := commandsSection{title: group.Title}
		for _, sub := range cmd.Commands() {
			if sub.GroupID == group.ID && sub.IsAvailableCommand() {
				section.commands = append(section.commands, sub)
			}
		}

		if len(section.commands) > 0 {
			sections = append(sections, section)
		}
	}

	rest := commandsSection{title: "Commands"}
	if len(sections) > 0 {
		rest.title = "Additional commands"
	}

	for _, sub := range cmd.Commands() {
		if sub.GroupID == "" && sub.IsAvailableCommand() {
			rest.commands = append(rest.commands, sub)
		}
	}

	if len(rest.commands) > 0 {
		sections = append(sections, rest)
	}

	return
}

// hasCommands tells whether cmd has subcommands help shows
func hasCommands(cmd *cobra.Command) bool {
	for _, sub := range cmd.Commands() {
		if sub.IsAvailableCommand() {
			return true
		}
	}

	return false
}

// synopsis is a command with the arguments it takes, as its use line names
// them, without flags nor trailing argument lists: "logs SERVICE", "exec
// SERVICE [COMMAND]", "tunnel [SERVICE]"
func synopsis(cmd *cobra.Command) string {
	var (
		parts    = []string{cmd.Name()}
		skipping bool
	)

	for i, field := range strings.Fields(cmd.Use) {
		switch {
		case i == 0:
		case skipping:
			// the rest of a bracketed flag: "[--database ID|NAME]"
			skipping = !strings.HasSuffix(field, "]")
		case strings.HasPrefix(field, "[-"):
			skipping = !strings.HasSuffix(field, "]")
		case field == "[flags]", field == "[OPTIONS]", field == "[ARG...]":
		default:
			parts = append(parts, field)
		}
	}

	return strings.Join(parts, " ")
}

// synopsisWidth is the width of the synopsis column of cmd's command list:
// its widest synopsis, at most synopsisMaxWidth
func synopsisWidth(cmd *cobra.Command) (width int) {
	for _, section := range commandSections(cmd) {
		for _, sub := range section.commands {
			if w := runewidth.StringWidth(synopsis(sub)); w <= synopsisMaxWidth {
				width = max(width, w)
			}
		}
	}

	return
}

// writeCommands lists commands, a synopsis column then the description,
// wrapped to width
func writeCommands(b *strings.Builder, commands []*cobra.Command, column, width int) {
	indent := 2 + column + 3

	for _, sub := range commands {
		name := synopsis(sub)
		short := strings.TrimSpace(sub.Short)

		if runewidth.StringWidth(name) > column {
			// too long for the column: the description goes below it
			b.WriteString("  " + name + "\n" + strings.Repeat(" ", indent))
		} else {
			b.WriteString("  " + runewidth.FillRight(name, column) + "   ")
		}

		b.WriteString(wrapText(short, indent, width))
	}
}

// wrapText wraps text in words to width, the text starting at column
// indent and every line it wraps to indented as much
func wrapText(text string, indent, width int) string {
	var (
		b      strings.Builder
		column = indent
	)

	for i, word := range strings.Fields(text) {
		w := runewidth.StringWidth(word)

		if i > 0 {
			if column+1+w > width {
				b.WriteString("\n" + strings.Repeat(" ", indent))
				column = indent
			} else {
				b.WriteString(" ")
				column++
			}
		}

		b.WriteString(word)
		column += w
	}

	b.WriteString("\n")
	return b.String()
}

// visibleFlags is flags without the ones help does not list: hidden flags
// and --help, which every command has; nil when none is left
func visibleFlags(flags *pflag.FlagSet) *pflag.FlagSet {
	visible := pflag.NewFlagSet("visible", pflag.ContinueOnError)
	visible.SortFlags = flags.SortFlags

	flags.VisitAll(func(flag *pflag.Flag) {
		if !flag.Hidden && flag.Name != "help" {
			visible.AddFlag(flag)
		}
	})

	if !visible.HasFlags() {
		return nil
	}

	return visible
}

// flagUsages lists flags with their descriptions wrapped to width
func flagUsages(flags *pflag.FlagSet, width int) string {
	return flags.FlagUsagesWrapped(width - 1)
}

// exampleLines are the lines of a command's examples, indented alike
// whatever indentation the Example text has
func exampleLines(example string) (lines []string) {
	for _, line := range strings.Split(strings.TrimSpace(example), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}

	return
}

// writeEnvironment lists environment variables and what they do
func writeEnvironment(b *strings.Builder, env string) {
	var (
		names []string
		texts []string
		width int
	)

	for _, line := range strings.Split(env, "\n") {
		name, text, _ := strings.Cut(strings.TrimSpace(line), "\t")
		names = append(names, name)
		texts = append(texts, strings.TrimSpace(text))
		width = max(width, len(name))
	}

	for i, name := range names {
		fmt.Fprintf(b, "  %-*s   %s\n", width, name, texts[i])
	}
}

// commandDocs is the web page documenting cmd: its reference page, or the
// documentation home for kool itself
func commandDocs(cmd *cobra.Command) string {
	if !cmd.HasParent() {
		return docsURL
	}

	return commandDocsURL + strings.ReplaceAll(cmd.CommandPath(), " ", "-")
}
