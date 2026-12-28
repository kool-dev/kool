package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"os"
	"strings"
	"testing"

	"github.com/creack/pty"
)

const testSecretValue = "sk-Pa55word-xyz"

type fakeSecretsAPI struct {
	list    *api.SecretList
	change  *api.SecretChange
	err     error
	calls   []string
	setWith string
}

func (f *fakeSecretsAPI) List(_ context.Context, environment string) (*api.SecretList, json.RawMessage, error) {
	f.calls = append(f.calls, "list "+environment)
	raw, _ := json.Marshal(f.list)
	return f.list, raw, f.err
}

func (f *fakeSecretsAPI) Set(_ context.Context, environment, name, value string) (*api.SecretChange, json.RawMessage, error) {
	f.calls, f.setWith = append(f.calls, "set "+environment+" "+name), value
	raw, _ := json.Marshal(f.change)
	return f.change, raw, f.err
}

func (f *fakeSecretsAPI) Remove(_ context.Context, environment, name string) (*api.SecretChange, json.RawMessage, error) {
	f.calls = append(f.calls, "rm "+environment+" "+name)
	raw, _ := json.Marshal(f.change)
	return f.change, raw, f.err
}

type fakePassword struct {
	value string
	err   error
	asked int
}

func (f *fakePassword) Password(string) (string, error) {
	f.asked++
	return f.value, f.err
}

func secretEnv() environment.EnvStorage {
	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_DEPLOY_DOMAIN", "app.example.com")
	return env
}

func fakeSecretSet(fake *fakeSecretsAPI, stdin string) (*KoolCloudSecretSet, *shell.FakeShell, *fakePassword) {
	sh, prompt := &shell.FakeShell{MockInStream: strings.NewReader(stdin)}, &fakePassword{}
	return &KoolCloudSecretSet{DefaultKoolService{sh}, secretEnv(), fake, prompt}, sh, prompt
}

// openTerminal opens a terminal where typed was typed
func openTerminal(t *testing.T, typed string) *os.File {
	t.Helper()

	master, tty, err := pty.Open()
	if err != nil {
		t.Fatalf("failed to open a terminal: %v", err)
	}
	t.Cleanup(func() {
		_ = tty.Close()
		_ = master.Close()
	})
	if _, err = master.WriteString(typed); err != nil {
		t.Fatalf("failed to type in the terminal: %v", err)
	}

	return tty
}

func said(sh *shell.FakeShell) string {
	return strings.Join(append(append(append([]string{}, sh.OutLines...), sh.SuccessLines...), sh.InfoLines...), "\n")
}

func TestCloudSecretSetFromStdin(t *testing.T) {
	for stdin, want := range map[string]string{
		testSecretValue:                     testSecretValue,
		testSecretValue + "\n":              testSecretValue,
		testSecretValue + "\r\n":            testSecretValue,
		" two\nlines \n\n":                  " two\nlines \n",
		strings.Repeat("x", 16384):          strings.Repeat("x", 16384),
		strings.Repeat("x", 16384) + "\r\n": strings.Repeat("x", 16384),
	} {
		fake := &fakeSecretsAPI{change: &api.SecretChange{Name: "STRIPE_KEY", Created: true, Pending: "redeploy"}}
		set, sh, prompt := fakeSecretSet(fake, stdin)

		if err := set.Execute([]string{"STRIPE_KEY"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if fake.setWith != want || prompt.asked != 0 || len(fake.calls) != 1 || fake.calls[0] != "set app.example.com STRIPE_KEY" {
			t.Errorf("unexpected call: %v, asked %d times", fake.calls, prompt.asked)
		}
		if out := said(sh); !strings.Contains(out, "STRIPE_KEY set in app.example.com") || !strings.Contains(out, "next deploy") || strings.Contains(out, testSecretValue) {
			t.Errorf("unexpected output: %s", out)
		}
	}
}

func TestCloudSecretSetAsksInATerminal(t *testing.T) {
	fake := &fakeSecretsAPI{change: &api.SecretChange{Name: "STRIPE_KEY", Pending: "restart"}}
	set, sh, prompt := fakeSecretSet(fake, "not this")
	tty := openTerminal(t, "")
	sh.MockIsTerminal, sh.MockInStream, sh.MockErrStream, prompt.value = true, tty, tty, testSecretValue

	if err := set.Execute([]string{"STRIPE_KEY"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out := said(sh); fake.setWith != testSecretValue || !strings.Contains(out, "replaced") || !strings.Contains(out, "stopped and started") {
		t.Errorf("unexpected result: %s", out)
	}

	prompt.err = shell.ErrUserCancelled
	if err := set.Execute([]string{"STRIPE_KEY"}); !errors.Is(err, shell.ErrUserCancelled) || len(fake.calls) != 1 {
		t.Errorf("expected nothing to be set after cancelling, got %v", err)
	}
}

func TestCloudSecretSetNeverReadsATerminalInTheOpen(t *testing.T) {
	// typed with an end of file, so that a plain read of it would end
	const typed = "typed-in-the-open\n\x04"

	// kool cloud secret set STRIPE_KEY > result.json
	fake := &fakeSecretsAPI{change: &api.SecretChange{Name: "STRIPE_KEY"}}
	set, sh, prompt := fakeSecretSet(fake, "")
	tty := openTerminal(t, typed)
	sh.MockInStream, sh.MockErrStream, sh.MockOutStream, prompt.value = tty, tty, &bytes.Buffer{}, testSecretValue
	if err := set.Execute([]string{"STRIPE_KEY"}); err != nil || prompt.asked != 1 || fake.setWith != testSecretValue {
		t.Errorf("stdout redirected: expected the hidden prompt, asked %d times: %v", prompt.asked, err)
	}

	// and with 2> errors.log there is nowhere to ask
	fake = &fakeSecretsAPI{change: &api.SecretChange{Name: "STRIPE_KEY"}}
	set, sh, prompt = fakeSecretSet(fake, "")
	sh.MockInStream, sh.MockErrStream = openTerminal(t, typed), &bytes.Buffer{}
	if err := set.Execute([]string{"STRIPE_KEY"}); err == nil || !strings.Contains(err.Error(), "stderr") || prompt.asked != 0 || len(fake.calls) != 0 {
		t.Errorf("stderr redirected: expected a refusal, got %v %v", err, fake.calls)
	}
}

func TestCloudSecretSetRefuses(t *testing.T) {
	for name, one := range map[string]struct{ name, stdin, want string }{
		"empty":    {"STRIPE_KEY", "\n", "empty"},
		"large":    {"STRIPE_KEY", strings.Repeat("x", 16385), "16 KB"},
		"bad name": {"STRIPE-KEY", testSecretValue, "letters, numbers"},
		"latin-1":  {"STRIPE_KEY", "pass\xe9", "UTF-8"},
	} {
		fake := &fakeSecretsAPI{}
		set, _, _ := fakeSecretSet(fake, one.stdin)
		if err := set.Execute([]string{one.name}); err == nil || !strings.Contains(err.Error(), one.want) || len(fake.calls) != 0 {
			t.Errorf("%s: unexpected result: %v %v", name, err, fake.calls)
		}
	}
}

func TestCloudSecretSetNeverRepeatsAValueGivenAsArgument(t *testing.T) {
	for _, args := range [][]string{{"STRIPE_KEY", testSecretValue}, {"STRIPE_KEY=" + testSecretValue}} {
		cmd := NewCloudSecretSetCommand(NewKoolCloudSecretSet())
		out := &bytes.Buffer{}
		cmd.SetOut(out)
		cmd.SetErr(out)
		cmd.SetArgs(args)
		err := cmd.Execute()
		if err == nil || strings.Contains(err.Error()+out.String(), testSecretValue) {
			t.Errorf("expected a refusal without the value, got %v", err)
		}
	}
}

func TestCloudSecretSetNeverRepeatsAValueParsedAsAFlag(t *testing.T) {
	for _, value := range []string{"--" + testSecretValue, "-" + testSecretValue, "--" + testSecretValue + "=x", "--=" + testSecretValue, "--json=" + testSecretValue} {
		cobraOut, _, err := runUsageCase(t, "", "cloud", "secret", "set", "STRIPE_KEY", value)

		var usage *usageError
		if !errors.As(err, &usage) {
			t.Fatalf("%s: expected a usage error, got %T %v", value, err, err)
		}
		// a shorthand's error repeats the value without its dash
		if out := cobraOut + errorTextOf(t, err); strings.Contains(out, "Pa55word") || !strings.Contains(out, "only the name") {
			t.Errorf("%s: expected a refusal without the value, got %s", value, out)
		}
	}
}

func TestCloudSecretSetNeverRepeatsAValueGivenAsOutput(t *testing.T) {
	for _, args := range [][]string{{"--output=" + testSecretValue}, {"--output=" + testSecretValue, "--json"}} {
		cobraOut, _, err := runUsageCase(t, "", append([]string{"cloud", "secret", "set", "STRIPE_KEY"}, args...)...)
		if err == nil {
			t.Fatalf("%v: expected an error", args)
		}
		if out := cobraOut + errorTextOf(t, err); strings.Contains(out, "Pa55word") || !strings.Contains(out, "--output") {
			t.Errorf("expected a refusal without the value, got %s", out)
		}
	}
}

func TestCloudSecretList(t *testing.T) {
	fake := &fakeSecretsAPI{list: &api.SecretList{Secrets: []api.Secret{{Name: "STRIPE_KEY", UpdatedAt: "2026-12-27"}}, Pending: "none"}}
	sh, table := &shell.FakeShell{}, &shell.FakeTableWriter{}
	list := &KoolCloudSecretList{DefaultKoolService{sh}, secretEnv(), fake, table}

	if err := list.Execute(nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if table.TableOut != "Name | Last set\nSTRIPE_KEY | 2026-12-27\n" || len(sh.InfoLines) != 0 {
		t.Errorf("unexpected output: %s %v", table.TableOut, sh.InfoLines)
	}

	sh.MockIsJSONOutput = true
	if err := list.Execute(nil); err != nil || len(sh.OutLines) != 1 || !strings.Contains(sh.OutLines[0], `"pending":"none"`) {
		t.Errorf("unexpected JSON: %v %v", sh.OutLines, err)
	}
}

func TestCloudSecretListEmpty(t *testing.T) {
	sh, table := &shell.FakeShell{}, &shell.FakeTableWriter{}
	list := &KoolCloudSecretList{DefaultKoolService{sh}, secretEnv(), &fakeSecretsAPI{list: &api.SecretList{}}, table}

	if err := list.Execute(nil); err != nil || table.CalledRender || !strings.Contains(said(sh), "No secrets in app.example.com") {
		t.Errorf("unexpected result: %v %s", err, said(sh))
	}
}

func TestCloudSecretRemove(t *testing.T) {
	for name, one := range map[string]struct {
		yes, terminal, confirms, removes bool
	}{
		"with --yes":                  {yes: true, removes: true},
		"no terminal, no --yes":       {},
		"confirmed in a terminal":     {terminal: true, confirms: true, removes: true},
		"not confirmed in a terminal": {terminal: true},
	} {
		fake := &fakeSecretsAPI{change: &api.SecretChange{Name: "STRIPE_KEY", Pending: "redeploy"}}
		prompt := &shell.FakePromptSelect{MockConfirm: map[string]bool{"Remove the secret %s of %s? Its value can't be brought back.": one.confirms}}
		remove := &KoolCloudSecretRemove{DefaultKoolService{&shell.FakeShell{MockIsTerminal: one.terminal}}, &KoolCloudSecretRemoveFlags{Yes: one.yes}, secretEnv(), fake, prompt}

		err := remove.Execute([]string{"STRIPE_KEY"})
		if (err == nil) != one.removes || (len(fake.calls) == 1) != one.removes {
			t.Errorf("%s: unexpected result: %v %v", name, err, fake.calls)
		}
	}
}

func TestCloudSecretErrorsSayWhatToDo(t *testing.T) {
	for status, want := range map[int]string{403: "'secrets' permission", 404: "secret list"} {
		var apiErr *api.ErrAPI
		if err := explainSecretError(&api.ErrAPI{Status: status}); !errors.As(err, &apiErr) || !strings.Contains(apiErr.Hint, want) {
			t.Errorf("%d: unexpected hint: %v", status, err)
		}
	}

	kept := &api.ErrAPI{Status: 403, Hint: "Kool's own"}
	if _ = explainSecretError(kept); kept.Hint != "Kool's own" {
		t.Errorf("the hint of Kool.dev Cloud is lost: %s", kept.Hint)
	}
}

func TestCloudSecretNeedsADomain(t *testing.T) {
	if cloudCommandSkipsDomain(NewCloudSecretCommand()) {
		t.Error("kool cloud secret acts on one environment, so it needs its domain")
	}
}
