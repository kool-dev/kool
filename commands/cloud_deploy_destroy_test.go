package commands

import (
	"errors"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"strings"
	"testing"
)

func TestNewDeployDestroyCommand(t *testing.T) {
	destroy := NewKoolDeployDestroy()
	cmd := NewDeployDestroyCommand(destroy)
	if cmd.Use != "destroy" {
		t.Errorf("bad command use: %s", cmd.Use)
	}

	if _, ok := destroy.env.(*environment.DefaultEnvStorage); !ok {
		t.Error("unexpected default env on destroy")
	}
}

func TestDeployDestroyExec(t *testing.T) {
	destroy := &KoolDeployDestroy{
		*(newDefaultKoolService().Fake()),
		environment.NewFakeEnvStorage(),
		*api.NewDeployDestroy(),
		&KoolDeployDestroyFlags{Yes: true},
	}

	destroy.env.Set("KOOL_API_TOKEN", "fake token")
	restoreAPIBaseURL(t)
	destroy.env.Set("KOOL_API_URL", "http://127.0.0.1:1/api")

	args := []string{}

	if err := destroy.Execute(args); !strings.Contains(err.Error(), "missing deploy domain") {
		t.Errorf("unexpected error - expected missing deploy domain, got: %v", err)
	}

	destroy.env.Set("KOOL_DEPLOY_DOMAIN", "domain.com")

	destroy.apiDestroy.Endpoint.(*api.DefaultEndpoint).Fake()
	destroy.apiDestroy.Endpoint.(*api.DefaultEndpoint).MockErr(errors.New("failed call"))

	if err := destroy.Execute(args); !strings.Contains(err.Error(), "failed call") {
		t.Errorf("unexpected error - expected failed call, got: %v", err)
	}

	destroy.apiDestroy.Endpoint.(*api.DefaultEndpoint).MockErr(nil)
	destroy.apiDestroy.Endpoint.(*api.DefaultEndpoint).MockResp(&api.DeployDestroyResponse{
		Environment: struct {
			ID int `json:"id"`
		}{
			ID: 100,
		},
	})

	if err := destroy.Execute(args); err != nil {
		t.Errorf("unexpected error, got: %v", err)
	}

	if !strings.Contains(destroy.shell.(*shell.FakeShell).SuccessOutput[0].(string), "ID: 100") {
		t.Errorf("did not get success message")
	}
}

func TestDeployDestroyJSON(t *testing.T) {
	destroy := &KoolDeployDestroy{
		*(newDefaultKoolService().Fake()),
		environment.NewFakeEnvStorage(),
		*api.NewDeployDestroy(),
		&KoolDeployDestroyFlags{Yes: true},
	}
	destroy.env.Set("KOOL_DEPLOY_DOMAIN", "domain.com")
	destroy.shell.(*shell.FakeShell).MockIsJSONOutput = true

	destroy.apiDestroy.Endpoint.(*api.DefaultEndpoint).Fake()
	destroy.apiDestroy.Endpoint.(*api.DefaultEndpoint).MockResp(&api.DeployDestroyResponse{
		Environment: struct {
			ID int `json:"id"`
		}{ID: 100},
	})

	if err := destroy.Execute(nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	lines := destroy.shell.(*shell.FakeShell).OutLines
	if len(lines) != 1 || lines[0] != `{"status":"scheduled","domain":"domain.com","environment_id":100}` {
		t.Errorf("expected one JSON result line on stdout, got %q", lines)
	}
}

// fakeDestroy is a kool cloud destroy of domain.com whose API call succeeds
func fakeDestroy(yes bool) *KoolDeployDestroy {
	destroy := &KoolDeployDestroy{
		*(newDefaultKoolService().Fake()),
		environment.NewFakeEnvStorage(),
		*api.NewDeployDestroy(),
		&KoolDeployDestroyFlags{Yes: yes},
	}
	destroy.env.Set("KOOL_DEPLOY_DOMAIN", "domain.com")

	destroy.apiDestroy.Endpoint.(*api.DefaultEndpoint).Fake()
	destroy.apiDestroy.Endpoint.(*api.DefaultEndpoint).MockResp(&api.DeployDestroyResponse{
		Environment: struct {
			ID int `json:"id"`
		}{ID: 100},
	})

	return destroy
}

func TestDeployDestroyWithoutTerminalNeedsYes(t *testing.T) {
	for _, jsonOutput := range []bool{false, true} {
		destroy := fakeDestroy(false)
		fake := destroy.shell.(*shell.FakeShell)
		fake.MockIsJSONOutput = jsonOutput
		// a terminal does not matter with --json: it never asks
		fake.MockIsTerminal = jsonOutput

		err := destroy.Execute(nil)

		var fielded shell.FieldsError
		if !errors.As(err, &fielded) || fielded.Fields["code"] != "confirmation_required" || !strings.Contains(err.Error(), "needs --yes") {
			t.Fatalf("json=%v: expected a confirmation_required error, got %v", jsonOutput, err)
		}

		if fake.CalledSuccess || len(fake.OutLines) > 0 || fake.CalledPrintf {
			t.Errorf("json=%v: nothing may be destroyed nor asked without --yes", jsonOutput)
		}
	}
}

func TestDeployDestroyConfirmation(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		destroyed bool
		err       string
		cancelled bool
	}{
		{"domain typed", "domain.com\n", true, "", false},
		{"domain typed with spaces, no newline", "  domain.com ", true, "", false},
		{"another domain", "other.com\n", false, `"other.com" is not domain.com: nothing was deleted`, false},
		{"nothing typed", "\n", false, `"" is not domain.com`, false},
		{"stdin closed (Ctrl-D)", "", false, "cancelled: domain.com was not destroyed, nothing was deleted", true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			destroy := fakeDestroy(false)
			fake := destroy.shell.(*shell.FakeShell)
			fake.MockIsTerminal = true
			fake.MockInStream = strings.NewReader(c.input)

			err := destroy.Execute(nil)

			if c.cancelled && shell.IsUserCancelledError(err) {
				// commands end cleanly (exit 0) on ErrUserCancelled
				t.Fatalf("a cancelled destroy must fail the command, got %v", err)
			}

			switch {
			case c.err != "":
				if err == nil || !strings.HasPrefix(err.Error(), c.err) {
					t.Fatalf("expected error %q, got %v", c.err, err)
				}
			case err != nil:
				t.Fatalf("unexpected error: %v", err)
			}

			if !fake.CalledWarning || !fake.CalledPrintf {
				t.Error("expected the warning and the question")
			}

			if fake.CalledSuccess != c.destroyed {
				t.Errorf("expected destroyed=%v", c.destroyed)
			}
		})
	}
}

func TestDeployDestroyCancelledFailsTheCommand(t *testing.T) {
	for input, want := range map[string]string{
		"":            "cancelled: domain.com was not destroyed, nothing was deleted",
		"other.com\n": `"other.com" is not domain.com: nothing was deleted`,
	} {
		destroy := fakeDestroy(false)
		fake := destroy.shell.(*shell.FakeShell)
		fake.MockIsTerminal = true
		fake.MockInStream = strings.NewReader(input)

		cmd := NewDeployDestroyCommand(destroy)
		cmd.SetArgs([]string{})
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true

		// main exits 1 on any error the command returns
		if err := cmd.Execute(); err == nil || err.Error() != want {
			t.Errorf("input %q: expected the command to fail with %q, got %v", input, want, err)
		}

		if fake.CalledSuccess {
			t.Errorf("input %q: nothing may be destroyed", input)
		}

		for _, line := range fake.WarningLines {
			if strings.Contains(line, "Operation Cancelled") {
				t.Errorf("input %q: a cancelled destroy is not a clean exit, got %q", input, line)
			}
		}
	}
}
