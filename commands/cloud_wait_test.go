package commands

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"kool-dev/kool/services/cloud/api"
	"os"
	"sync"
	"testing"
)

// watchedWait makes startWait animate, as in a terminal, and keeps the
// steps it starts, so a test can tell whether a spinner still draws
type watchedWait struct {
	mu    sync.Mutex
	steps []*ui.Step
	texts []string
}

func watchWait(t *testing.T) *watchedWait {
	t.Helper()

	w := &watchedWait{}
	original := startWait
	t.Cleanup(func() { startWait = original })

	startWait = func(_ shell.Shell, text string) *ui.Step {
		step := ui.StartStep(ui.StepOptions{Out: io.Discard, Live: io.Discard, Animate: true}, text)

		w.mu.Lock()
		w.steps = append(w.steps, step)
		w.texts = append(w.texts, text)
		w.mu.Unlock()

		return step
	}

	return w
}

// drawing tells whether a spinner started by startWait is still drawing
func (w *watchedWait) drawing() bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	for _, step := range w.steps {
		if step.Spinner() != nil && step.Spinner().Active() {
			return true
		}
	}

	return false
}

func (w *watchedWait) started() []string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return append([]string(nil), w.texts...)
}

// interactiveProbe is a fake shell that runs a check when a command takes
// over the terminal (a log stream, an exec session)
type interactiveProbe struct {
	*shell.FakeShell
	onInteractive func()
}

func (p *interactiveProbe) Interactive(command builder.Command, extraArgs ...string) error {
	p.onInteractive()
	return p.FakeShell.Interactive(command, extraArgs...)
}

func TestCloudLogsSpinnerStopsBeforeTheLogsStream(t *testing.T) {
	wait := watchWait(t)

	l := fakeKoolDeployLogs()
	l.env.Set("KOOL_DEPLOY_DOMAIN", "app.example.com")
	l.Flags.Follow = true

	cloud := l.cloud.(*fakeK8S)
	cloud.MockAuthenticateCloudService = "app"
	cloud.MockKubectlKube = &builder.FakeCommand{}

	var drawingAtStream, streamed bool
	l.shell = &interactiveProbe{FakeShell: &shell.FakeShell{}, onInteractive: func() {
		streamed = true
		drawingAtStream = wait.drawing()
	}}

	if err := l.Execute([]string{"app"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if texts := wait.started(); len(texts) != 1 || texts[0] != "Connecting to app" {
		t.Errorf("expected one wait while connecting, got %q", texts)
	}
	if !streamed || drawingAtStream {
		t.Errorf("the spinner must stop before the logs stream (streamed %v, drawing %v)", streamed, drawingAtStream)
	}
}

func TestCloudLogsSpinnerStopsOnFailure(t *testing.T) {
	for name, setup := range map[string]func(*fakeK8S){
		"credentials refused": func(f *fakeK8S) { f.MockAuthenticateErr = errors.New("forbidden") },
		"no kubectl":          func(f *fakeK8S) { f.MockKubectlErr = errors.New("no kubectl") },
	} {
		t.Run(name, func(t *testing.T) {
			wait := watchWait(t)

			l := fakeKoolDeployLogs()
			l.env.Set("KOOL_DEPLOY_DOMAIN", "app.example.com")
			setup(l.cloud.(*fakeK8S))

			if err := l.Execute([]string{"app"}); err == nil {
				t.Fatal("expected an error")
			}
			if len(wait.started()) != 1 || wait.drawing() {
				t.Error("the spinner must be gone before the error is printed")
			}
		})
	}
}

func TestCloudExecSpinnerStopsBeforeTheSession(t *testing.T) {
	wait := watchWait(t)

	e := &KoolDeployExec{
		*(newDefaultKoolService().Fake()),
		&KoolDeployExecFlags{"default"},
		environment.NewFakeEnvStorage(),
		&fakeK8S{MockAuthenticateCloudService: "app", MockKubectlKube: &builder.FakeCommand{}},
	}
	e.env.Set("KOOL_DEPLOY_DOMAIN", "app.example.com")

	var drawingAtSession, started bool
	e.shell = &interactiveProbe{FakeShell: &shell.FakeShell{}, onInteractive: func() {
		started = true
		drawingAtSession = wait.drawing()
	}}

	if err := e.Execute([]string{"app", "--", "sh"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if texts := wait.started(); len(texts) != 1 || texts[0] != "Connecting to app" {
		t.Errorf("expected one wait while connecting, got %q", texts)
	}
	if !started || drawingAtSession {
		t.Errorf("the spinner must stop before the session starts (started %v, drawing %v)", started, drawingAtSession)
	}
}

// renderProbe is a fake table writer that runs a check when it renders
type renderProbe struct {
	*shell.FakeTableWriter
	onRender func()
}

func (p *renderProbe) Render() {
	p.onRender()
	p.FakeTableWriter.Render()
}

// callProbe is a fake databases API that runs a check on every call
type callProbe struct {
	*fakeDatabasesAPI
	onCall func()
}

func (p *callProbe) List(ctx context.Context) ([]api.Database, []json.RawMessage, error) {
	p.onCall()
	return p.fakeDatabasesAPI.List(ctx)
}

func (p *callProbe) Secret(ctx context.Context, ref string) (*api.DatabaseSecret, json.RawMessage, error) {
	p.onCall()
	return p.fakeDatabasesAPI.Secret(ctx, ref)
}

func TestCloudDBListSpinnerRunsWhileListingOnly(t *testing.T) {
	wait := watchWait(t)

	var drawingAtCall, drawingAtRender bool
	fake := &callProbe{
		fakeDatabasesAPI: &fakeDatabasesAPI{rows: []api.Database{{ID: 7, Kind: api.DatabaseKindManaged, Name: "db-orders", Engine: "mysql"}}},
		onCall:           func() { drawingAtCall = wait.drawing() },
	}
	list, _, table := fakeDBList(nil)
	list.api = fake
	list.table = &renderProbe{FakeTableWriter: table, onRender: func() { drawingAtRender = wait.drawing() }}

	if err := list.Execute(nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !drawingAtCall {
		t.Error("expected the spinner while Kool.dev Cloud answers")
	}
	if !table.CalledRender || drawingAtRender {
		t.Error("the spinner must stop before the table")
	}
}

func TestCloudDBSecretSpinnerStopsBeforePrinting(t *testing.T) {
	wait := watchWait(t)

	secret, raw := testDBSecret()
	var drawingAtCall bool
	fake := &callProbe{
		fakeDatabasesAPI: &fakeDatabasesAPI{secret: secret, secretRaw: raw},
		onCall:           func() { drawingAtCall = wait.drawing() },
	}
	s, sh := fakeDBSecret(nil, "")
	s.api = fake

	if err := s.Execute([]string{"db-orders"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !drawingAtCall || wait.drawing() {
		t.Errorf("expected the spinner during the call only (during %v, after %v)", drawingAtCall, wait.drawing())
	}
	if texts := wait.started(); len(texts) != 1 || texts[0] != "Reading the credentials of db-orders" {
		t.Errorf("unexpected wait: %q", texts)
	}
	if len(sh.OutLines) == 0 {
		t.Error("expected the credentials printed")
	}
}

func TestCloudDBWaitIsSilentWithoutATerminal(t *testing.T) {
	// the real startWait: no terminal, so no spinner and no line at all,
	// and the output is what it was before there was a wait
	fake := &fakeDatabasesAPI{err: errors.New("down")}
	list, sh, _ := fakeDBList(fake)
	out, errOut := &syncWriter{}, &syncWriter{}
	sh.MockOutStream, sh.MockErrStream = out, errOut

	if err := list.Execute(nil); err == nil {
		t.Fatal("expected the error")
	}

	if out.String() != "" || errOut.String() != "" || len(sh.OutLines) != 0 || len(sh.InfoLines) != 0 {
		t.Errorf("expected no output, got stdout %q stderr %q lines %v %v", out.String(), errOut.String(), sh.OutLines, sh.InfoLines)
	}
}

// syncWriter is a buffer safe to read while a spinner may write to it
type syncWriter struct {
	mu  sync.Mutex
	buf []byte
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	return len(p), nil
}

func (w *syncWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}

func TestStepSymbolFollowsTheColorOfItsStream(t *testing.T) {
	t.Setenv("CLICOLOR_FORCE", "1")
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}

	done := "\x1b[32m" + ui.DefaultSymbols().Success + "\x1b[0m Deploy created"

	// --output json: the outcome line is a neutral Info line on stderr, so
	// the step colors its symbol itself, as stderr may be
	sh := &shell.FakeShell{MockIsJSONOutput: true, MockOutStream: io.Discard, MockErrStream: io.Discard}
	startStep(sh, "Creating deploy").Done("Deploy created")
	if len(sh.InfoLines) != 1 || sh.InfoLines[0] != done {
		t.Errorf("expected the symbol colored on stderr's line, got %q", sh.InfoLines)
	}
	if len(sh.OutLines) != 0 {
		t.Errorf("stdout must stay free for the JSON, got %q", sh.OutLines)
	}

	// text: the outcome line goes to stdout
	sh = &shell.FakeShell{MockOutStream: io.Discard, MockErrStream: io.Discard}
	startStep(sh, "Creating deploy").Done("Deploy created")
	if len(sh.OutLines) != 1 || sh.OutLines[0] != done {
		t.Errorf("expected the symbol colored on stdout's line, got %q", sh.OutLines)
	}
}
