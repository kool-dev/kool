package k8s

import (
	"errors"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"os"
	"strings"
	"testing"
)

func TestAuthenticate(t *testing.T) {
	k := NewDefaultK8S()
	k.deployExec.Endpoint.(*api.DefaultEndpoint).Fake()

	expectedErr := errors.New("call error")
	k.deployExec.Endpoint.(*api.DefaultEndpoint).MockErr(expectedErr)

	if _, err := k.Authenticate("foo", "bar", ""); !errors.Is(err, expectedErr) {
		t.Error("unexpected error return from Authenticate")
	}

	k.deployExec.Endpoint.(*api.DefaultEndpoint).MockErr(nil)
	k.deployExec.Endpoint.(*api.DefaultEndpoint).MockResp(&api.DeployExecResponse{
		Server:    "server",
		Namespace: "ns",
		Path:      "path",
		Token:     "",
		CA:        "ca",
	})

	if _, err := k.Authenticate("foo", "bar", ""); !strings.Contains(err.Error(), "failed to generate access credentials") {
		t.Errorf("unexpected error from DeployExec call: %v", err)
	}

	k.deployExec.Endpoint.(*api.DefaultEndpoint).MockResp(&api.DeployExecResponse{
		Server:    "server",
		Namespace: "ns",
		Path:      "path",
		Token:     "token",
		CA:        "ca",
	})

	t.Setenv("TMPDIR", t.TempDir())
	defer k.Cleanup(&shell.FakeShell{})

	if cloudService, err := k.Authenticate("foo", "bar", ""); err != nil {
		t.Errorf("unexpected error from Authenticate call: %v", err)
	} else if cloudService != "path" {
		t.Errorf("unexpected cloudService return: %s", cloudService)
	}
}

func TestCleanup(t *testing.T) {
	k := NewDefaultK8S()

	k.configPath = t.TempDir() + "/config"
	if err := os.WriteFile(k.configPath, []byte("ca"), 0600); err != nil {
		t.Fatal(err)
	}

	fakeShell := &shell.FakeShell{}
	k.Cleanup(fakeShell)

	if fakeShell.CalledWarning {
		t.Error("should not have warned on removing the file")
	}

	k.configPath = t.TempDir() + "/missing"
	fakeShell = &shell.FakeShell{}
	k.Cleanup(fakeShell)

	if !fakeShell.CalledWarning || len(fakeShell.WarningOutput) != 2 {
		t.Error("should have warned on removing the file once")
	}
}

func TestKubectl(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())

	k := NewDefaultK8S()
	k.deployExec.Endpoint.(*api.DefaultEndpoint).Fake()

	k.deployExec.Endpoint.(*api.DefaultEndpoint).MockResp(&api.DeployExecResponse{
		Server:    "server",
		Namespace: "ns",
		Path:      "path",
		Token:     "token",
		CA:        "ca",
	})

	fakeShell := &shell.FakeShell{}

	if _, err := k.Kubectl(fakeShell); !strings.Contains(err.Error(), "but did not auth") {
		t.Error("should get error before authenticating")
	}

	if _, err := k.Authenticate("foo", "bar", ""); err != nil {
		t.Fatal(err)
	}
	defer k.Cleanup(fakeShell)

	if cmd, _ := k.Kubectl(fakeShell); cmd.Cmd() != "kubectl" {
		t.Error("should use kubectl")
	} else if len(cmd.Args()) != 2 || cmd.Args()[0] != "--kubeconfig" || cmd.Args()[1] != k.configPath {
		t.Error("expected isolated kubeconfig")
	}

	fakeShell.MockLookPath = errors.New("err")

	if cmd, _ := k.Kubectl(fakeShell); cmd.Cmd() != "kool" {
		t.Error("should use kool")
	}
}
