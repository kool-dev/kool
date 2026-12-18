package commands

import (
	"bytes"
	"errors"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"strings"
	"testing"
)

func TestPickLoginTarget(t *testing.T) {
	const question = "Which project does the new environment belong to?"

	projectRequired := func() error {
		return &api.ErrAPI{Code: "project_required", Projects: []api.Choice{
			{ID: 7, Name: "shop", Team: "acme"},
			{ID: 9, Name: "blog"},
		}}
	}

	setup := func(t *testing.T, terminal, json bool, answer string, askErr error) (*shell.FakeShell, *shell.FakePromptSelect, *bytes.Buffer) {
		t.Helper()

		team, project := api.Target()
		original := authPromptSelect
		t.Cleanup(func() {
			authPromptSelect = original
			api.SetTarget(team, project)
		})
		api.SetTarget("", "")

		prompt := &shell.FakePromptSelect{
			MockAnswer: map[string]string{question: answer},
			MockError:  map[string]error{question: askErr},
		}
		authPromptSelect = func() shell.PromptSelect { return prompt }

		errOut := new(bytes.Buffer)
		return &shell.FakeShell{MockIsTerminal: terminal, MockIsJSONOutput: json, MockErrStream: errOut}, prompt, errOut
	}

	t.Run("stops the spinner, then asks and sends the pick", func(t *testing.T) {
		sh, prompt, errOut := setup(t, true, false, "7 - shop (team acme)", nil)

		var stopped, stoppedBeforeAsk bool
		picked, err := pickLoginTarget(sh, projectRequired(), func() {
			stopped = true
			stoppedBeforeAsk = !prompt.CalledAsk
		})

		if err != nil || !picked {
			t.Fatalf("expected a pick, got picked=%v err=%v", picked, err)
		}
		if !stopped || !stoppedBeforeAsk {
			t.Error("expected beforeAsk to run before the question")
		}
		if _, project := api.Target(); project != "7" {
			t.Errorf("expected project 7 to be sent from now on, got %q", project)
		}
		if !strings.Contains(errOut.String(), "--project 7") {
			t.Errorf("expected the --project hint, got %q", errOut.String())
		}
	})

	t.Run("a cancelled question returns its error", func(t *testing.T) {
		cancelled := errors.New("cancelled")
		sh, _, _ := setup(t, true, false, "", cancelled)

		picked, err := pickLoginTarget(sh, projectRequired(), nil)

		if picked || !errors.Is(err, cancelled) {
			t.Fatalf("expected the cancel error, got picked=%v err=%v", picked, err)
		}
		if _, project := api.Target(); project != "" {
			t.Errorf("expected no project to be set, got %q", project)
		}
	})

	for name, c := range map[string]struct {
		terminal, json bool
		err            error
	}{
		"not a terminal":         {false, false, projectRequired()},
		"json output":            {true, true, projectRequired()},
		"not an API error":       {true, false, errors.New("boom")},
		"another API error code": {true, false, &api.ErrAPI{Code: "forbidden"}},
		"nothing to pick":        {true, false, &api.ErrAPI{Code: "project_required"}},
	} {
		t.Run("does not ask: "+name, func(t *testing.T) {
			sh, prompt, _ := setup(t, c.terminal, c.json, "7 - shop (team acme)", nil)

			stopped := false
			picked, err := pickLoginTarget(sh, c.err, func() { stopped = true })

			if picked || err != nil {
				t.Fatalf("expected no pick and no error, got picked=%v err=%v", picked, err)
			}
			if prompt.CalledAsk || stopped {
				t.Error("expected no question and the spinner left to the caller")
			}
		})
	}
}
