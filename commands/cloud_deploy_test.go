package commands

import (
	"context"
	"errors"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/api"
	"kool-dev/kool/services/cloud/setup"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestNewKoolDeploy(t *testing.T) {
	kd := NewKoolDeploy(NewCloud())

	if _, is := kd.env.(*environment.DefaultEnvStorage); !is {
		t.Error("failed asserting default env storage")
	}

	if _, is := kd.cloud.env.(*environment.DefaultEnvStorage); !is {
		t.Error("failed asserting default cloud.env storage")
	}

	if _, is := kd.setupParser.(*setup.DefaultCloudSetupParser); !is {
		t.Error("failed asserting default cloud setup parser")
	}
}

func fakeKoolDeploy(pwd string) *KoolDeploy {
	c := NewCloud()
	c.Fake()
	return &KoolDeploy{
		*(newDefaultKoolService().Fake()),
		c,
		setup.NewDefaultCloudSetupParser(pwd),
		&KoolCloudDeployFlags{},
		environment.NewFakeEnvStorage(),
		nil,
		nil,
		time.Time{},
		nil,
	}
}

func TestCreateReleaseFileNoConfig(t *testing.T) {
	fake := fakeKoolDeploy("")

	if _, err := fake.createReleaseFile(); err == nil || !strings.Contains(err.Error(), "no kool.cloud.yml config files found") {
		t.Errorf("expected error on createReleaseFile when no kool.deploy.yml exists in current working directory; got: %v", err)
	}
}

func TestCreateReleaseFileCreatesTgz(t *testing.T) {
	tmpDir := t.TempDir()
	mockConfig(tmpDir, t, nil)

	fake := fakeKoolDeploy(tmpDir)
	fake.env.Set("PWD", tmpDir)

	if err := fake.loadAndValidateConfig(); err != nil {
		t.Errorf("unexpected error on loadAndValidateConfig; got: %v", err)
	}

	if tg, err := fake.createReleaseFile(); err != nil {
		t.Errorf("unexpected error on createReleaseFile; got: %v", err)
	} else if _, err := os.Stat(tg); err != nil {
		t.Errorf("expected tgz file to be created; got: %v", err)
	}
}

func TestCreateReleaseFileCreatesTgzWithEnvFile(t *testing.T) {
	tmpDir := t.TempDir()
	mockConfig(tmpDir, t, []byte("services:\n  foo:\n    image: bar\n    env:\n      source: 'foo.env'\n"))

	if err := os.WriteFile(filepath.Join(tmpDir, "foo.env"), []byte("FOO=BAR"), os.ModePerm); err != nil {
		t.Fatal(err)
	}

	fake := fakeKoolDeploy(tmpDir)
	fake.env.Set("PWD", tmpDir)

	if err := fake.loadAndValidateConfig(); err != nil {
		t.Errorf("unexpected error on loadAndValidateConfig; got: %v", err)
	}

	if tg, err := fake.createReleaseFile(); err != nil {
		t.Errorf("unexpected error on createReleaseFile; got: %v", err)
	} else if _, err := os.Stat(tg); err != nil {
		t.Errorf("expected tgz file to be created; got: %v", err)
	}

	if !fake.shell.(*shell.FakeShell).CalledPrintln {
		t.Error("expected Println to have been called on shell")
	} else if !strings.Contains(fake.shell.(*shell.FakeShell).OutLines[0], "Compressing files:") {
		t.Error("expected to print 'Compressing files:'")
	} else if !strings.Contains(fake.shell.(*shell.FakeShell).OutLines[1], "- "+filepath.Join(tmpDir, "kool.cloud.yml")) {
		t.Error("expected to print '- " + filepath.Join(tmpDir, "kool.cloud.yml") + "'")
	} else if !strings.Contains(fake.shell.(*shell.FakeShell).OutLines[2], "- "+filepath.Join(tmpDir, "docker-compose.yml")) {
		t.Error("expected to print '- " + filepath.Join(tmpDir, "docker-compose.yml") + "'")
	} else if !strings.Contains(fake.shell.(*shell.FakeShell).OutLines[3], "- "+filepath.Join(tmpDir, "foo.env")) {
		t.Error("expected to print '- " + filepath.Join(tmpDir, "foo.env") + "'")
	}
}

func TestCreateReleaseFileCreatesTgzWithEnvironmentFile(t *testing.T) {
	tmpDir := t.TempDir()
	mockConfig(tmpDir, t, []byte("services:\n  foo:\n    image: bar\n    environment: 'bar.env'\n"))

	if err := os.WriteFile(filepath.Join(tmpDir, "bar.env"), []byte("BAR=FOO"), os.ModePerm); err != nil {
		t.Fatal(err)
	}

	fake := fakeKoolDeploy(tmpDir)
	fake.env.Set("PWD", tmpDir)

	if err := fake.loadAndValidateConfig(); err != nil {
		t.Errorf("unexpected error on loadAndValidateConfig; got: %v", err)
	}

	if tg, err := fake.createReleaseFile(); err != nil {
		t.Errorf("unexpected error on createReleaseFile; got: %v", err)
	} else if _, err := os.Stat(tg); err != nil {
		t.Errorf("expected tgz file to be created; got: %v", err)
	}

	if !fake.shell.(*shell.FakeShell).CalledPrintln {
		t.Error("expected Println to have been called on shell")
	} else if !strings.Contains(fake.shell.(*shell.FakeShell).OutLines[0], "Compressing files:") {
		t.Error("expected to print 'Compressing files:'")
	} else if !strings.Contains(fake.shell.(*shell.FakeShell).OutLines[1], "- "+filepath.Join(tmpDir, "kool.cloud.yml")) {
		t.Error("expected to print '- " + filepath.Join(tmpDir, "kool.cloud.yml") + "'")
	} else if !strings.Contains(fake.shell.(*shell.FakeShell).OutLines[2], "- "+filepath.Join(tmpDir, "docker-compose.yml")) {
		t.Error("expected to print '- " + filepath.Join(tmpDir, "docker-compose.yml") + "'")
	} else if !strings.Contains(fake.shell.(*shell.FakeShell).OutLines[3], "- "+filepath.Join(tmpDir, "bar.env")) {
		t.Error("expected to print '- " + filepath.Join(tmpDir, "bar.env") + "'")
	}
}

func TestCleanupReleaseFile(t *testing.T) {
	tmpDir := t.TempDir()
	mockConfig(tmpDir, t, nil)

	fake := fakeKoolDeploy("")
	fake.env.Set("PWD", tmpDir)

	f := filepath.Join(tmpDir, "kool.cloud.yml")
	fake.cleanupReleaseFile(f)
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Errorf("expected file to be removed")
	}

	fake.cleanupReleaseFile(f)
	if !fake.shell.(*shell.FakeShell).CalledError {
		t.Errorf("expected for Error to have been called on shell")
	}
	if !strings.Contains(fake.shell.(*shell.FakeShell).Err.Error(), "error trying to remove temporary tarball") {
		t.Errorf("expected to print proper error message if file removal fails")
	}
}

func TestLoadAndValidateConfig(t *testing.T) {
	fake := fakeKoolDeploy("")

	tmpDir := t.TempDir()
	fake.env.Set("PWD", tmpDir)

	if err := fake.loadAndValidateConfig(); err == nil || !strings.Contains(err.Error(), "could not find required file") {
		t.Error("failed getting proper error out of loadAndValidateConfig when no kool.cloud.yml exists in current working directory")
	} else if !strings.Contains(err.Error(), cloud.ConfigReferenceURL) || !strings.Contains(err.Error(), cloud.DeploySkillURL) {
		t.Errorf("a missing kool.cloud.yml should point at the reference and the deploy skill, got %v", err)
	}

	mockConfig(tmpDir, t, []byte("services:\n\tfoo:\n"))

	if err := fake.loadAndValidateConfig(); err == nil || !strings.Contains(err.Error(), "found character that cannot start") {
		t.Errorf("unexpcted error on loadAndValidateConfig with bad config: %v", err)
	}

	mockConfig(tmpDir, t, nil)

	if err := fake.loadAndValidateConfig(); err != nil {
		t.Errorf("unexpcted error on loadAndValidateConfig when file exists: %v", err)
	}

	if fake.cloudConfig.Cloud.Services == nil {
		t.Error("failed loading cloud config")
	}

	if len(fake.cloudConfig.Cloud.Services) != 1 {
		t.Error("service count mismatch - should be 1")
	} else if *fake.cloudConfig.Cloud.Services["foo"].Image != "bar" {
		t.Error("failed loading service foo image 'bar'")
	}
}

func mockConfig(tmpDir string, t *testing.T, mock []byte) {
	if mock == nil {
		mock = []byte("services:\n  foo:\n    image: bar\n")
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "kool.cloud.yml"), mock, os.ModePerm); err != nil {
		t.Fatal(err)
	}
}

// fakeDeployStatuses returns a fetch function that replies with the given
// statuses in order; an empty status means a failed status check
func fakeDeployStatuses(statuses ...string) (fetch func() (*api.DeployStatusResponse, error), calls *int) {
	calls = new(int)
	fetch = func() (*api.DeployStatusResponse, error) {
		status := statuses[*calls]
		*calls++
		if status == "" {
			return nil, errors.New("\n503 - unavailable\n")
		}
		return &api.DeployStatusResponse{Status: status, Error: "error for " + status}, nil
	}
	return
}

func TestPollDeployStatusFinalStates(t *testing.T) {
	for _, final := range []string{"success", "failed", "timedout", "cancelled"} {
		fake := fakeKoolDeploy("")
		fetch, calls := fakeDeployStatuses("building", "deploying", "deploying", final)
		var waits []time.Duration

		status, err := fake.pollDeployStatus(context.Background(), fetch, func(d time.Duration) { waits = append(waits, d) }, nil)

		if err != nil {
			t.Errorf("unexpected error polling until %s: %v", final, err)
		}
		if status == nil || status.Status != final {
			t.Errorf("expected final status %s; got %+v", final, status)
		}
		if *calls != 4 {
			t.Errorf("expected 4 status checks until %s; got %d", final, *calls)
		}
		if expected := []time.Duration{2 * time.Second, 2 * time.Second, 2 * time.Second}; !reflect.DeepEqual(waits, expected) {
			t.Errorf("expected waits %v; got %v", expected, waits)
		}

		lines := fake.shell.(*shell.FakeShell).OutLines
		if expected := []string{"> deploy: building", "> deploy: deploying", "> deploy: " + final}; !reflect.DeepEqual(lines, expected) {
			t.Errorf("expected status changes %v; got %v", expected, lines)
		}
	}
}

func TestPollDeployStatusRetriesFailedChecks(t *testing.T) {
	fake := fakeKoolDeploy("")
	fetch, calls := fakeDeployStatuses("deploying", "", "", "", "deploying", "", "failed")
	var waits []time.Duration

	status, err := fake.pollDeployStatus(context.Background(), fetch, func(d time.Duration) { waits = append(waits, d) }, nil)

	if err != nil {
		t.Errorf("unexpected error when status checks recover: %v", err)
	}
	if status == nil || status.Status != "failed" {
		t.Errorf("expected failed status; got %+v", status)
	}
	if *calls != 7 {
		t.Errorf("expected 7 status checks; got %d", *calls)
	}

	// backoff doubles while checks fail and resets after one succeeds
	expected := []time.Duration{2 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 2 * time.Second, 2 * time.Second}
	if !reflect.DeepEqual(waits, expected) {
		t.Errorf("expected waits %v; got %v", expected, waits)
	}

	fakeShell := fake.shell.(*shell.FakeShell)
	if !fakeShell.CalledWarning {
		t.Error("expected a warning for failed status checks")
	} else if warning := fakeShell.WarningOutput[0].(string); !strings.Contains(warning, "attempt 1 of 5") || !strings.Contains(warning, "503 - unavailable") {
		t.Errorf("unexpected warning for failed status check: %q", warning)
	}
}

func TestPollDeployStatusGivesUp(t *testing.T) {
	fake := fakeKoolDeploy("")
	fetch, calls := fakeDeployStatuses("deploying", "", "", "", "", "", "success")
	var waits []time.Duration

	status, err := fake.pollDeployStatus(context.Background(), fetch, func(d time.Duration) { waits = append(waits, d) }, nil)

	if err == nil || err.Error() != "failed checking deploy status 5 times in a row: 503 - unavailable" {
		t.Errorf("unexpected error after failed status checks: %v", err)
	}
	if status == nil || status.Status != "deploying" {
		t.Errorf("expected last known status; got %+v", status)
	}
	if *calls != 6 {
		t.Errorf("expected 6 status checks; got %d", *calls)
	}

	expected := []time.Duration{2 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 10 * time.Second}
	if !reflect.DeepEqual(waits, expected) {
		t.Errorf("expected waits %v; got %v", expected, waits)
	}
}

func TestPollDeployStatusStopsOnceWaitingEnds(t *testing.T) {
	fake := fakeKoolDeploy("")
	fetch, calls := fakeDeployStatuses("building", "deploying", "deploying", "success")
	ctx, cancel := context.WithCancel(context.Background())

	// waiting ends (timeout or interrupt) during the second wait
	var waits int
	status, err := fake.pollDeployStatus(ctx, fetch, func(time.Duration) {
		if waits++; waits == 2 {
			cancel()
		}
	}, nil)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected polling to stop with the context error; got %v", err)
	}
	if status == nil || status.Status != "deploying" {
		t.Errorf("expected last known status; got %+v", status)
	}
	if *calls != 2 {
		t.Errorf("expected no status check once waiting ended; got %d checks", *calls)
	}

	lines := fake.shell.(*shell.FakeShell).OutLines
	if expected := []string{"> deploy: building", "> deploy: deploying"}; !reflect.DeepEqual(lines, expected) {
		t.Errorf("expected nothing printed once waiting ended; got %v", lines)
	}
}

func TestPollDeployStatusStopsDuringCheck(t *testing.T) {
	fake := fakeKoolDeploy("")
	ctx, cancel := context.WithCancel(context.Background())

	// waiting ends while a status check is in flight, which then fails
	status, err := fake.pollDeployStatus(ctx, func() (*api.DeployStatusResponse, error) {
		cancel()
		return nil, context.Canceled
	}, func(time.Duration) {
		t.Error("expected no wait once waiting ended")
	}, nil)

	if !errors.Is(err, context.Canceled) || status != nil {
		t.Errorf("expected polling to stop with the context error; got %+v, %v", status, err)
	}

	fakeShell := fake.shell.(*shell.FakeShell)
	if fakeShell.CalledWarning || len(fakeShell.OutLines) > 0 {
		t.Errorf("expected nothing printed once waiting ended; got %v %v", fakeShell.WarningOutput, fakeShell.OutLines)
	}
}

func TestSleepContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	start := time.Now()
	sleepContext(ctx, time.Minute)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("expected the sleep to end once the context is done; took %s", elapsed)
	}

	start = time.Now()
	sleepContext(context.Background(), 10*time.Millisecond)
	if elapsed := time.Since(start); elapsed < 10*time.Millisecond {
		t.Errorf("expected to sleep for the given duration; took %s", elapsed)
	}
}

func TestDeployFailedError(t *testing.T) {
	tests := []struct {
		status   api.DeployStatusResponse
		logsURL  string
		expected string
	}{
		{api.DeployStatusResponse{Status: "failed"}, "", "deploy failed"},
		{api.DeployStatusResponse{Status: "failed"}, "https://kool.dev/deploys/1", "deploy failed\nLogs available at: https://kool.dev/deploys/1"},
		{api.DeployStatusResponse{Status: "failed", Error: " pods not ready \n"}, "https://kool.dev/deploys/1", "deploy failed: pods not ready\nLogs available at: https://kool.dev/deploys/1"},
		{api.DeployStatusResponse{Status: "timedout", Error: "build took too long"}, "", "deploy timed out: build took too long"},
		{api.DeployStatusResponse{Status: "cancelled", Error: "stopped"}, "", "deploy cancelled: stopped"},
		{
			api.DeployStatusResponse{Status: "failed", Error: "migrate hook failed", Hint: "check your migrations", Detail: "SQLSTATE[42S01]"},
			"https://kool.dev/deploys/1",
			"deploy failed: migrate hook failed\nHint: check your migrations\nDetail: SQLSTATE[42S01]\nLogs available at: https://kool.dev/deploys/1",
		},
		{
			// credentials quoted by the diagnostics never reach the output
			api.DeployStatusResponse{Status: "failed", Error: "connect mysql://app:hunter2@db/app failed", Hint: "check DB_PASSWORD='hunter2'", Detail: "DB_PASSWORD=hunter2 DB_HOST=db"},
			"https://kool.dev/deploys/1",
			"deploy failed: connect mysql://app:[REDACTED]@db/app failed\nHint: check DB_PASSWORD='[REDACTED]'\nDetail: DB_PASSWORD=[REDACTED] DB_HOST=db\nLogs available at: https://kool.dev/deploys/1",
		},
		{
			// a Kubernetes event reason mentioning a secret is not a credential
			api.DeployStatusResponse{Status: "failed", Error: "pods not ready",
				Detail: "app: FailedToRetrieveImagePullSecret: Unable to retrieve some image pull secrets (registry-credentials); attempting to pull the image may not succeed."},
			"",
			"deploy failed: pods not ready\nDetail: app: FailedToRetrieveImagePullSecret: Unable to retrieve some image pull secrets (registry-credentials); attempting to pull the image may not succeed.",
		},
	}

	for _, tt := range tests {
		if err := deployFailedError(&tt.status, tt.logsURL); err.Error() != tt.expected {
			t.Errorf("expected error %q; got %q", tt.expected, err.Error())
		}
	}

	if err := deployFailedError(&tests[len(tests)-1].status, ""); !strings.Contains(err.Error(), "Unable to retrieve") {
		t.Errorf("expected the event message kept readable; got %q", err.Error())
	}
}

func TestDeployFailedErrorWithCode(t *testing.T) {
	tests := []struct {
		status   api.DeployStatusResponse
		expected string
	}{
		{
			// a panel that classifies failures: the code and the page on how to fix it
			api.DeployStatusResponse{Status: "failed", Error: "UPGRADE FAILED: context deadline exceeded", Hint: "give service web a bigger size",
				Detail: "web: OOMKilled (limit 512Mi)", Code: "out-of-memory", Category: "oom", DocsURL: "https://kool.dev/errors/out-of-memory"},
			"deploy failed: UPGRADE FAILED: context deadline exceeded\nHint: give service web a bigger size\nDetail: web: OOMKilled (limit 512Mi)\n" +
				"Error code: out-of-memory (how to fix it: https://kool.dev/errors/out-of-memory)\nLogs available at: https://kool.dev/deploys/1",
		},
		{
			api.DeployStatusResponse{Status: "failed", Error: "boom", Code: "unknown-failure"},
			"deploy failed: boom\nError code: unknown-failure\nLogs available at: https://kool.dev/deploys/1",
		},
		{
			// cancelled is not a failure
			api.DeployStatusResponse{Status: "failed", Error: "The deploy was cancelled while building images.", Code: "deploy-cancelled", Category: "cancelled"},
			"deploy cancelled: The deploy was cancelled while building images.\nError code: deploy-cancelled\nLogs available at: https://kool.dev/deploys/1",
		},
	}

	for _, tt := range tests {
		if err := deployFailedError(&tt.status, "https://kool.dev/deploys/1"); err.Error() != tt.expected {
			t.Errorf("expected error %q; got %q", tt.expected, err.Error())
		}
	}

	// --output json gets the code, hint and pages as fields of their own
	var fielded shell.FieldsError
	err := deployFailedError(&tests[0].status, "https://kool.dev/deploys/1")
	if !errors.As(err, &fielded) || fielded.Fields["code"] != "out-of-memory" || fielded.Fields["hint"] != "give service web a bigger size" ||
		fielded.Fields["docs_url"] != "https://kool.dev/errors/out-of-memory" || fielded.Fields["logs_url"] != "https://kool.dev/deploys/1" {
		t.Errorf("unexpected error fields: %#v", fielded.Fields)
	}

	// an error the API classified on deploy/create
	apiErr := apiErrorWithFields(&api.ErrAPI{Status: 500, Message: "Unable to connect to the server", Code: "cluster-unreachable",
		Hint: "check your cluster", DocsURL: "https://kool.dev/errors/cluster-unreachable"})
	if !errors.As(apiErr, &fielded) || fielded.Fields["code"] != "cluster-unreachable" || fielded.Fields["hint"] != "check your cluster" {
		t.Errorf("unexpected API error fields: %#v", fielded.Fields)
	}

	// one it did not classify is left as it was
	plain := &api.ErrAPI{Status: 500, Message: "boom"}
	if apiErrorWithFields(plain) != error(plain) {
		t.Error("expected an unclassified API error to be returned as is")
	}
}

func TestBuildFailedError(t *testing.T) {
	failed := &cloud.BuildStepError{Step: "build", Service: "app", ExitCode: 2, Err: errors.New("exit status 2")}
	reported := &api.DeployErrorResponse{Code: "build-failed", DocsURL: "https://kool.dev/errors/build-failed"}

	err := buildFailedError(failed, reported, "https://kool.dev/deploys/1")
	expected := "building images failed: docker build of service 'app' failed with exit code 2: exit status 2\n" +
		"Error code: build-failed (how to fix it: https://kool.dev/errors/build-failed)\nLogs available at: https://kool.dev/deploys/1"
	if err.Error() != expected {
		t.Errorf("expected error %q; got %q", expected, err.Error())
	}

	// an older panel, or a report that did not go through: no code
	err = buildFailedError(failed, nil, "")
	if err.Error() != "building images failed: docker build of service 'app' failed with exit code 2: exit status 2" {
		t.Errorf("unexpected error without a reported code: %q", err.Error())
	}

	// Ctrl-C is a cancelled deploy that exits as the signal did
	for _, code := range []int{130, 143} {
		cancelled := &cloud.BuildStepError{Step: "build", Service: "app", ExitCode: code, Cancelled: true, Err: errors.New("signal")}
		err = buildFailedError(cancelled, reported, "https://kool.dev/deploys/1")

		var exitable shell.ErrExitable
		if !errors.As(err, &exitable) || exitable.Code != code {
			t.Fatalf("expected an exitable error with code %d; got %#v", code, err)
		}

		if err.Error() != "deploy cancelled: interrupted during docker build of service 'app'; nothing was deployed" {
			t.Errorf("unexpected cancelled error: %q", err.Error())
		}
	}

	// interrupted, though docker exited with a code of its own
	cancelled := &cloud.BuildStepError{Step: "push", Service: "app", ExitCode: 1, Cancelled: true, Err: errors.New("exit status 1")}
	var exitable shell.ErrExitable
	if !errors.As(buildFailedError(cancelled, nil, ""), &exitable) || exitable.Code != 130 {
		t.Errorf("expected exit code 130 for an interrupted push; got %#v", exitable)
	}

	// SIGTERM received while docker exited 1: the CLI exits as the signal
	cancelled.Signal = syscall.SIGTERM
	if !errors.As(buildFailedError(cancelled, nil, ""), &exitable) || exitable.Code != 143 {
		t.Errorf("expected exit code 143 for a terminated push; got %#v", exitable)
	}

	// any other error is reported as it was
	if err = buildFailedError(errors.New("service app has no build configuration"), nil, ""); err.Error() != "building images failed: service app has no build configuration" {
		t.Errorf("unexpected error: %q", err.Error())
	}
}

func TestWithDeployLogs(t *testing.T) {
	timeoutErr := errors.New("timeout waiting deploy to finish")

	if err := withDeployLogs(timeoutErr, ""); err != timeoutErr {
		t.Errorf("expected the same error without logs URL; got %v", err)
	}

	err := withDeployLogs(timeoutErr, "https://kool.dev/deploys/1")
	if err.Error() != "timeout waiting deploy to finish\nLogs available at: https://kool.dev/deploys/1" {
		t.Errorf("unexpected error with logs URL: %v", err)
	}
	if !errors.Is(err, timeoutErr) {
		t.Error("expected the error with logs URL to wrap the original error")
	}
}

func fakeStartedDeploy() *api.DeployCreateResponse {
	deploy := &api.DeployCreateResponse{LogsUrl: "https://kool.dev/deploys/44417"}
	deploy.Deploy.ID = 44417
	deploy.Deploy.Url = "https://app.example.com"
	deploy.Deploy.Environment.Name = "app"
	return deploy
}

func TestWaitDeployInterrupted(t *testing.T) {
	for sig, code := range map[os.Signal]int{os.Interrupt: 130, syscall.SIGTERM: 143} {
		fake := fakeKoolDeploy("")
		interrupted := make(chan os.Signal, 1)
		interrupted <- sig

		var stopped, succeeded bool
		err := fake.waitDeploy(fakeStartedDeploy(), make(chan deployWaitResult), make(chan time.Time), interrupted, func(ok bool) {
			stopped, succeeded = true, ok
		})

		if !stopped || succeeded {
			t.Errorf("expected the loading indicator stopped as not succeeded; got stopped=%v succeeded=%v", stopped, succeeded)
		}

		var exitable shell.ErrExitable
		if !errors.As(err, &exitable) || exitable.Code != code {
			t.Errorf("expected exit code %d on %s; got %v", code, sig, err)
			continue
		}

		for _, expected := range []string{
			"while waiting for deploy 44417 to finish",
			"keeps rolling out on Kool.dev Cloud and was neither cancelled nor reported as failed",
			"https://kool.dev/deploys/44417",
		} {
			if !strings.Contains(err.Error(), expected) {
				t.Errorf("expected interrupt message to contain %q; got %q", expected, err.Error())
			}
		}

		if strings.Contains(err.Error(), "deploy failed") {
			t.Errorf("an interrupt must not read as a failed deploy; got %q", err.Error())
		}
	}
}

func TestWaitDeployOutcomes(t *testing.T) {
	fake := fakeKoolDeploy("")
	finishes := make(chan deployWaitResult, 1)
	finishes <- deployWaitResult{status: &api.DeployStatusResponse{Status: "success"}}

	var succeeded bool
	if err := fake.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), make(chan os.Signal), func(ok bool) { succeeded = ok }); err != nil {
		t.Errorf("unexpected error for a successful deploy: %v", err)
	}
	if !succeeded || !fake.shell.(*shell.FakeShell).CalledSuccess {
		t.Error("expected the successful deploy to be reported as finished")
	}

	// a deploy that ended unsuccessfully must not stop the loading
	// indicator with its "Deploy finished." message
	for status, expected := range map[string]string{"failed": "deploy failed: pods not ready", "timedout": "deploy timed out: pods not ready"} {
		fake = fakeKoolDeploy("")
		finishes <- deployWaitResult{status: &api.DeployStatusResponse{Status: status, Error: "pods not ready"}}
		succeeded = true
		if err := fake.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), make(chan os.Signal), func(ok bool) { succeeded = ok }); err == nil || !strings.HasPrefix(err.Error(), expected) {
			t.Errorf("expected %q error; got %v", expected, err)
		}
		if succeeded {
			t.Errorf("expected the loading indicator stopped as not succeeded for a %s deploy", status)
		}
		if fake.shell.(*shell.FakeShell).CalledSuccess {
			t.Errorf("a %s deploy must not be reported as a success", status)
		}
	}

	timeout := make(chan time.Time, 1)
	timeout <- time.Now()
	succeeded = true
	if err := fake.waitDeploy(fakeStartedDeploy(), make(chan deployWaitResult), timeout, make(chan os.Signal), func(ok bool) { succeeded = ok }); err == nil || !strings.HasPrefix(err.Error(), "timeout waiting deploy to finish") {
		t.Errorf("expected timeout error; got %v", err)
	}
	if succeeded {
		t.Error("expected the loading indicator stopped as not succeeded on timeout")
	}
}

func TestPingWhileBuilding(t *testing.T) {
	fake := fakeKoolDeploy("")

	var pings atomic.Int32
	stop := fake.pingWhileBuilding(time.Millisecond, func() error {
		// the first ping fails, the next ones succeed: neither may change
		// how the deploy ends
		if pings.Add(1) == 1 {
			return errors.New("ping failed")
		}
		return nil
	}, true)

	deadline := time.Now().Add(5 * time.Second)
	for pings.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	stop()
	after := pings.Load()

	if after < 3 {
		t.Fatalf("expected the deploy pinged while building; got %d pings", after)
	}

	// stopped: no more pings, and stopping again (as the deferred stop does
	// after the build) is harmless
	time.Sleep(20 * time.Millisecond)
	stop()

	if pings.Load() != after {
		t.Errorf("expected no ping after stop; got %d more", pings.Load()-after)
	}

	fakeShell := fake.shell.(*shell.FakeShell)
	if !fakeShell.CalledError || fakeShell.Err == nil || fakeShell.Err.Error() != "ping failed" {
		t.Errorf("expected the failed ping printed; got %v", fakeShell.Err)
	}

	if len(fakeShell.OutLines) == 0 || fakeShell.OutLines[len(fakeShell.OutLines)-1] != "- ending deploy ping routine" {
		t.Errorf("expected the ping routine to end; got %v", fakeShell.OutLines)
	}
}

func TestPingWhileBuildingStopsBeforeFirstPing(t *testing.T) {
	fake := fakeKoolDeploy("")

	var pings atomic.Int32
	stop := fake.pingWhileBuilding(time.Hour, func() error {
		pings.Add(1)
		return nil
	}, false)

	stop()

	if pings.Load() != 0 || fake.shell.(*shell.FakeShell).CalledError {
		t.Error("expected no ping when the build ends before the first one")
	}
}

func TestBuildFailedErrorWithoutError(t *testing.T) {
	// a build failure is never turned into a success, nor a panic
	err := buildFailedError(nil, &api.DeployErrorResponse{Code: "build-failed"}, "https://kool.dev/deploys/1")

	if err == nil || !strings.HasPrefix(err.Error(), "building images failed: unknown error\nError code: build-failed") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestWaitDeploySuccessJSON(t *testing.T) {
	fake := fakeKoolDeploy("")
	fake.shell.(*shell.FakeShell).MockIsJSONOutput = true
	finishes := make(chan deployWaitResult, 1)
	finishes <- deployWaitResult{status: &api.DeployStatusResponse{Status: "success"}}

	if err := fake.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), make(chan os.Signal), func(bool) {}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	lines := fake.shell.(*shell.FakeShell).OutLines
	expected := `{"status":"success","deploy_id":44417,"environment":"app","url":"https://app.example.com","logs_url":"https://kool.dev/deploys/44417"}`
	if len(lines) != 1 || lines[0] != expected {
		t.Errorf("expected only the JSON result on stdout, got %q", lines)
	}

	// text output prints no JSON
	fake = fakeKoolDeploy("")
	finishes <- deployWaitResult{status: &api.DeployStatusResponse{Status: "success"}}
	if err := fake.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), make(chan os.Signal), func(bool) {}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, line := range fake.shell.(*shell.FakeShell).OutLines {
		if strings.HasPrefix(line, "{") {
			t.Errorf("no JSON expected in text output, got %q", line)
		}
	}
}

func TestProgressGoesToStderrInJSONMode(t *testing.T) {
	sh := &shell.FakeShell{MockIsJSONOutput: true}
	progress(sh, "  > deploy:", "running")
	if len(sh.OutLines) != 0 || !sh.CalledInfo {
		t.Errorf("expected the progress line off stdout in JSON mode; stdout got %q", sh.OutLines)
	}

	sh = &shell.FakeShell{}
	progress(sh, "  > deploy:", "running")
	if len(sh.OutLines) != 1 || sh.OutLines[0] != "> deploy: running" {
		t.Errorf("expected the progress line on stdout, got %q", sh.OutLines)
	}
}
