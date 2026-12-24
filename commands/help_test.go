package commands

import (
	"bytes"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/parser"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// newHelpTestRoot is a root command with every kool command, its output
// captured
func newHelpTestRoot(t *testing.T, args ...string) (root *cobra.Command, out *bytes.Buffer) {
	t.Helper()

	root = NewRootCmd(environment.NewFakeEnvStorage())
	AddCommands(root)

	out = &bytes.Buffer{}
	root.SetOut(out)
	root.SetErr(out)
	root.SetArgs(args)

	return
}

func TestRootHelpListsCommandsByGroup(t *testing.T) {
	root, out := newHelpTestRoot(t, "--help")

	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}

	help := out.String()

	// sections in order, each command in its own section
	order := []string{
		"USAGE\n  kool <command> [flags]",
		"START A PROJECT\n  create PRESET FOLDER",
		"DEVELOP LOCALLY\n  start [SERVICE...]",
		"  exec SERVICE COMMAND ",
		"DEPLOY\n  cloud COMMAND ",
		"KOOL CLI\n  info ",
		"FLAGS\n",
		"LEARN MORE\n  Use 'kool <command> --help' for more about a command.\n  Docs: https://kool.dev/docs\n",
	}

	at := 0
	for _, want := range order {
		i := strings.Index(help[at:], want)
		if i < 0 {
			t.Fatalf("help misses %q after offset %d:\n%s", want, at, help)
		}
		at += i
	}

	if strings.Contains(help, "--help ") || strings.Contains(help, "\x1b[") {
		t.Fatalf("help lists --help, or has escape codes off a terminal:\n%s", help)
	}

	for _, line := range strings.Split(help, "\n") {
		if len([]rune(line)) > 80 {
			t.Errorf("line wider than 80 columns off a terminal: %q", line)
		}
	}
}

func TestCloudHelpGroupsAndSections(t *testing.T) {
	root, out := newHelpTestRoot(t, "cloud", "--help")

	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}

	help := out.String()

	for _, want := range []string{
		"DEPLOY\n  setup    ",
		"  build    ",
		"  deploy   ",
		"  destroy  ",
		"INSPECT AND ACCESS\n  logs SERVICE   ",
		"  exec SERVICE [COMMAND]   ",
		"  tunnel [SERVICE]   ",
		"  db COMMAND   ",
		"MONITOR\n  watch COMMAND   ",
		"ACCOUNT\n  login    ",
		"  whoami   ",
		"  logout   ",
		"FLAGS\n      --domain string",
		"INHERITED FLAGS\n      --output string",
		"EXAMPLES\n  kool cloud login\n  kool cloud setup\n",
		"ENVIRONMENT\n  KOOL_API_TOKEN       API token",
		"Docs: https://kool.dev/docs/commands-reference/kool-cloud\n",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("cloud help misses %q:\n%s", want, help)
		}
	}

	// workflow order, not alphabetical
	if strings.Index(help, "  setup ") > strings.Index(help, "  deploy ") {
		t.Errorf("setup should come before deploy:\n%s", help)
	}
}

func TestCommandGroupsShowHelpWithoutToken(t *testing.T) {
	for _, args := range [][]string{{"cloud"}, {"cloud", "db"}, {"cloud", "watch"}, {"proxy"}, {"agents"}} {
		root, out := newHelpTestRoot(t, args...)

		if err := root.Execute(); err != nil {
			t.Fatalf("kool %v: %v", args, err)
		}

		if !strings.Contains(out.String(), "USAGE\n") {
			t.Fatalf("kool %v did not show its help:\n%s", args, out.String())
		}
	}
}

func TestUnknownSubcommandFailsWithSuggestions(t *testing.T) {
	cases := []struct {
		args    []string
		message string
		suggest string
	}{
		{[]string{"cloud", "deplyo"}, `unknown command "deplyo" for "kool cloud"`, "deploy"},
		{[]string{"cloud", "db", "lsit"}, `unknown command "lsit" for "kool cloud db"`, "list"},
		{[]string{"agents", "instal"}, `unknown command "instal" for "kool agents"`, "install"},
		{[]string{"proxy", "zzz"}, `unknown command "zzz" for "kool proxy"`, ""},
	}

	for _, c := range cases {
		root, out := newHelpTestRoot(t, c.args...)

		err := executeRoot(root, c.args)
		if err == nil {
			t.Fatalf("kool %v succeeded: a typo must not exit 0", c.args)
		}

		if !strings.HasPrefix(err.Error(), c.message) {
			t.Errorf("kool %v: unexpected error %q", c.args, err)
		}

		if c.suggest != "" && !strings.Contains(err.Error(), "Did you mean this?\n\t"+c.suggest) {
			t.Errorf("kool %v: no suggestion of %q in %q", c.args, c.suggest, err)
		}

		// the short usage is part of the error, printed by main
		if out.Len() != 0 {
			t.Errorf("kool %v: cobra must print nothing before the error, got:\n%s", c.args, out.String())
		}
		text := errorTextOf(t, err)
		if !strings.Contains(text, "\n  Usage:  kool ") || !strings.Contains(text, " --help\n") || strings.Contains(text, "FLAGS") {
			t.Errorf("kool %v: expected the short usage with the error, got:\n%s", c.args, text)
		}
	}
}

// errorTextOf is err as main prints it in text, on stderr
func errorTextOf(t *testing.T, err error) string {
	t.Helper()
	t.Setenv("KOOL_OUTPUT", "text")

	var out, errOut bytes.Buffer
	sh := shell.NewShell()
	sh.SetOutStream(&out)
	sh.SetErrStream(&errOut)
	sh.Error(err)

	if out.Len() != 0 {
		t.Errorf("an error must print nothing on stdout, got %q", out.String())
	}

	return errOut.String()
}

func TestRootUnknownCommandSuggests(t *testing.T) {
	root, _ := newHelpTestRoot(t, "statsu")

	err := root.Execute()
	if err == nil || !strings.HasPrefix(err.Error(), "command statsu not found") || !strings.Contains(err.Error(), "Did you mean this?\n\tstatus") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSynopsis(t *testing.T) {
	cases := map[string]string{
		"deploy":                                         "deploy",
		"logs [OPTIONS] SERVICE":                         "logs SERVICE",
		"exec SERVICE [--] [COMMAND] [ARG...]":           "exec SERVICE [COMMAND]",
		"docker [OPTIONS] IMAGE [COMMAND] [--] [ARG...]": "docker IMAGE [COMMAND]",
		"tunnel [SERVICE] [--database ID|NAME]":          "tunnel [SERVICE]",
		"cloud COMMAND [flags]":                          "cloud COMMAND",
		"secret ID|NAME":                                 "secret ID|NAME",
	}

	for use, want := range cases {
		if got := synopsis(&cobra.Command{Use: use}); got != want {
			t.Errorf("synopsis(%q) = %q, want %q", use, got, want)
		}
	}
}

func TestHelpWrapsToWidthAndColorsHeadings(t *testing.T) {
	cmd := &cobra.Command{Use: "demo", Short: "Demo"}
	cmd.AddCommand(&cobra.Command{Use: "a-very-long-command-name ARGUMENT", Short: "Does one thing and then many more things that need wrapping", Run: func(*cobra.Command, []string) {}})
	cmd.AddCommand(&cobra.Command{Use: "short", Short: "Short one", Run: func(*cobra.Command, []string) {}})

	var out bytes.Buffer
	renderHelp(cmd, &out, ui.NewStyle(true), 40)

	help := out.String()

	if !strings.Contains(help, "\x1b[1mCOMMANDS\x1b[0m") {
		t.Fatalf("headings not bold with color on:\n%q", help)
	}

	// a synopsis too long for the column puts its description below it
	if !strings.Contains(help, "  a-very-long-command-name ARGUMENT\n") {
		t.Fatalf("long synopsis not on its own line:\n%s", help)
	}

	// the command list wraps; LEARN MORE is fixed text
	commands, _, _ := strings.Cut(help, "LEARN MORE")
	for _, line := range strings.Split(commands, "\n") {
		plain := strings.NewReplacer("\x1b[1m", "", "\x1b[0m", "").Replace(line)
		if len([]rune(plain)) > 40 {
			t.Errorf("line wider than 40 columns: %q", plain)
		}
	}
}

func TestCommandDocs(t *testing.T) {
	root, _ := newHelpTestRoot(t)

	deploy, _, err := root.Find([]string{"cloud", "deploy"})
	if err != nil {
		t.Fatal(err)
	}

	if got := commandDocs(deploy); got != "https://kool.dev/docs/commands-reference/kool-cloud-deploy" {
		t.Fatalf("unexpected docs URL: %s", got)
	}

	if got := commandDocs(root); got != "https://kool.dev/docs" {
		t.Fatalf("unexpected root docs URL: %s", got)
	}
}

func TestCommandGroupHelpSubcommand(t *testing.T) {
	root, out := newHelpTestRoot(t, "cloud", "help", "deploy")

	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), "USAGE\n  kool cloud deploy [flags]") {
		t.Fatalf("kool cloud help deploy did not show the deploy help:\n%s", out.String())
	}

	root, out = newHelpTestRoot(t, "cloud", "help")

	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), "USAGE\n  kool cloud <command> [flags]") {
		t.Fatalf("kool cloud help did not show the cloud help:\n%s", out.String())
	}
}

func TestCommandGroupHelpReachesNestedCommands(t *testing.T) {
	cases := map[string][]string{
		"USAGE\n  kool agents install":     {"agents", "help", "install"},
		"USAGE\n  kool cloud db secret":    {"cloud", "db", "help", "secret"},
		"USAGE\n  kool cloud db secret ":   {"cloud", "help", "db", "secret"},
		"USAGE\n  kool proxy <command>":    {"proxy", "help"},
		"USAGE\n  kool agents <command>":   {"agents", "help"},
		"USAGE\n  kool cloud db <command>": {"cloud", "db", "help"},
	}

	for want, args := range cases {
		root, out := newHelpTestRoot(t, args...)

		if err := root.Execute(); err != nil {
			t.Fatalf("kool %v: %v", args, err)
		}

		if !strings.Contains(out.String(), want) {
			t.Errorf("kool %v did not show %q:\n%s", args, want, out.String())
		}
	}
}

func TestCommandGroupHelpOfUnknownCommandFails(t *testing.T) {
	cases := []struct {
		args    []string
		message string
		suggest string
	}{
		{[]string{"cloud", "help", "deplyo"}, `unknown command "deplyo" for "kool cloud"`, "deploy"},
		{[]string{"cloud", "help", "db", "lsit"}, `unknown command "lsit" for "kool cloud db"`, "list"},
		{[]string{"agents", "help", "instal"}, `unknown command "instal" for "kool agents"`, "install"},
	}

	for _, c := range cases {
		root, out := newHelpTestRoot(t, c.args...)

		err := root.Execute()
		if err == nil || !strings.HasPrefix(err.Error(), c.message) || !strings.Contains(err.Error(), "Did you mean this?\n\t"+c.suggest) {
			t.Errorf("kool %v: expected %q suggesting %q, got %v", c.args, c.message, c.suggest, err)
		}

		if strings.Contains(out.String(), "USAGE\n") {
			t.Errorf("kool %v showed a help for an unknown command:\n%s", c.args, out.String())
		}
	}
}

func TestRunHelpListsScripts(t *testing.T) {
	f := newFakeKoolRun(nil, nil)
	f.parser.(*parser.FakeParser).MockScripts = []string{"setup", "testing_script"}

	root := NewRootCmd(environment.NewFakeEnvStorage())
	cmd := NewRunCommand(f)
	root.AddCommand(cmd)
	SetRunUsageFunc(f, cmd)
	root.SetArgs([]string{"run", "--help"})

	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}

	help := strings.Join(f.shell.(*shell.FakeShell).OutLines, "\n")
	if !strings.Contains(help, "AVAILABLE SCRIPTS\n  setup\n  testing_script\n\nLEARN MORE") {
		t.Fatalf("kool run --help does not list the scripts before LEARN MORE:\n%s", help)
	}
}

func TestUnknownSubcommandWithJSONOutput(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "")

	root, out := newHelpTestRoot(t, "cloud", "deplyo", "--json")

	if err := root.Execute(); err == nil || !strings.HasPrefix(err.Error(), `unknown command "deplyo"`) {
		t.Fatalf("unexpected error: %v", err)
	}

	if env := environment.NewEnvStorage().Get("KOOL_OUTPUT"); env != "json" {
		t.Errorf("expected JSON output mode set for main to print the error, got %q", env)
	}

	if out.Len() != 0 {
		t.Errorf("expected no text usage in JSON mode, got %q", out.String())
	}
}

func TestUsageLineMentionsInheritedFlags(t *testing.T) {
	root, _ := newHelpTestRoot(t)

	destroy, _, err := root.Find([]string{"cloud", "destroy"})
	if err != nil {
		t.Fatal(err)
	}

	if got := usageLine(destroy); got != "kool cloud destroy [flags]" {
		t.Fatalf("unexpected usage line %q", got)
	}
}

func TestUnknownSubcommandWithJSONOutputFromEnvironment(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")

	root, out := newHelpTestRoot(t, "cloud", "deplyo")

	if err := root.Execute(); err == nil || !strings.HasPrefix(err.Error(), `unknown command "deplyo"`) {
		t.Fatalf("unexpected error: %v", err)
	}

	if out.Len() != 0 {
		t.Errorf("expected no text usage with KOOL_OUTPUT=json, got %q", out.String())
	}
}

func TestUnknownSubcommandOutputTextOverridesEnvironment(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")

	args := []string{"cloud", "deplyo", "--output", "text"}
	root, _ := newHelpTestRoot(t, args...)

	err := executeRoot(root, args)
	if err == nil || !strings.HasPrefix(err.Error(), `unknown command "deplyo"`) {
		t.Fatalf("unexpected error: %v", err)
	}

	if env := environment.NewEnvStorage().Get("KOOL_OUTPUT"); env != "text" {
		t.Errorf("expected --output text to win over KOOL_OUTPUT=json for main to print the error, got %q", env)
	}

	if text := errorTextOf(t, err); !strings.Contains(text, "  Usage:  kool cloud <command>") {
		t.Errorf("expected the text usage with --output text, got %q", text)
	}
}
