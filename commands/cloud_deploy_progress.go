package commands

import (
	"fmt"
	"io"
	"kool-dev/kool/core/redact"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/briandowns/spinner"
	"golang.org/x/term"
)

const (
	// deployHeartbeatInterval is the longest the output stays silent while
	// waiting without a spinner (CI, pipes, agents)
	deployHeartbeatInterval = 60 * time.Second
	// deployDeadlineGrace is how long past the deadline Kool.dev Cloud
	// reports for a deploy the CLI still waits for it to end. Once the job
	// gives up at that deadline, recording the failure and rolling back
	// takes up to about 240s more, and a deploy whose worker died is only
	// recorded once its job is retried, about 270s past the deadline: 300s
	// leaves a margin over both.
	deployDeadlineGrace = 300 * time.Second
	// deployDeadlineMaxExtension caps how far past the default timeout the
	// deadline Kool.dev Cloud reports can extend the wait
	deployDeadlineMaxExtension = time.Hour
	// deployDefaultWaitTimeout is how long the CLI waits for a deploy to end
	// when neither the user nor Kool.dev Cloud says otherwise
	deployDefaultWaitTimeout = 15 * time.Minute
	// spinnerLineOverhead is what the spinner adds to its suffix, in bytes:
	// a carriage return, the prefix, the spinner character (3 bytes) and a
	// space, plus one spare byte
	spinnerLineOverhead = 7
	// defaultTerminalWidth is taken when the terminal does not tell its own
	defaultTerminalWidth = 80
)

// liveLine is the spinner line shown while waiting in a terminal
type liveLine interface {
	// SetText updates what the spinner line says, in place
	SetText(text string)
	// Above prints permanent lines, clearing the spinner line first
	Above(print func())
}

// spinnerLine is the liveLine of a running spinner
type spinnerLine struct {
	s     *spinner.Spinner
	label string
	out   io.Writer
	width func() int
}

// newSpinnerLine returns the live line of the given spinner, or nil when
// it is not spinning (the output is not a terminal)
func newSpinnerLine(s *spinner.Spinner, label string, out io.Writer) liveLine {
	s.Lock()
	active := s.Active()
	s.Unlock()

	if !active {
		return nil
	}

	return &spinnerLine{s, label, out, terminalWidth}
}

// SetText updates the spinner suffix. The spinner line must fit a single
// terminal row: the spinner erases as many rows as it thinks its last
// frame took, counting bytes rather than columns, and would erase the
// lines printed above it otherwise. So the text is cut by bytes to the
// terminal width, the label left out when both do not fit.
func (l *spinnerLine) SetText(text string) {
	budget := l.width() - spinnerLineOverhead

	suffix := l.label
	if text != "" {
		suffix = text
		if len(l.label)+1+len(text) <= budget {
			suffix = l.label + " " + text
		}
	}

	l.s.Lock()
	defer l.s.Unlock()

	l.s.Suffix = " " + cutBytes(suffix, budget)
}

// cutBytes cuts text to at most max bytes, on a character boundary, ending
// with "..." when it was cut
func cutBytes(text string, max int) string {
	if len(text) <= max {
		return text
	}

	if max < len("...")+1 {
		return ""
	}

	cut := max - len("...")
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}

	return text[:cut] + "..."
}

// terminalWidth is the narrowest width of the terminals on the standard
// output (where the spinner wraps) and input (what the spinner measures)
func terminalWidth() int {
	width := 0

	for _, fd := range []int{int(os.Stdout.Fd()), int(os.Stdin.Fd())} {
		if !term.IsTerminal(fd) {
			continue
		}

		if w, _, err := term.GetSize(fd); err == nil && w > 0 && (width == 0 || w < width) {
			width = w
		}
	}

	if width == 0 {
		return defaultTerminalWidth
	}

	return width
}

// Above clears the spinner line and prints, holding the spinner meanwhile
func (l *spinnerLine) Above(print func()) {
	l.s.Lock()
	defer l.s.Unlock()

	if l.s.Active() {
		_, _ = fmt.Fprint(l.out, "\r\033[K")
	}

	print()
}

// deployWatch renders how a started deploy goes, from the statuses
// Kool.dev Cloud reports: a line on every status change (as every CLI
// does), and, from a panel that reports progress, a line on every step and
// state change, a live spinner line in a terminal, and a heartbeat line
// every deployHeartbeatInterval without one. Times are relative to when
// the watch started, right after "Deploy started.".
type deployWatch struct {
	shell   shell.Shell
	now     func() time.Time
	live    liveLine
	started time.Time

	// onDeadline is told the deadline Kool.dev Cloud reports for the
	// deploy, and the time on its clock when it did (zero when unknown)
	onDeadline func(deadlineAt string, panelNow, now time.Time)

	lastStatus string
	lastStep   string
	lastState  string
	stallShown string
	recovered  string
	lastLineAt time.Time
}

// newDeployWatch starts watching a deploy; live is nil without a spinner
func newDeployWatch(sh shell.Shell, now func() time.Time, live liveLine) *deployWatch {
	if now == nil {
		now = time.Now
	}

	started := now()

	return &deployWatch{shell: sh, now: now, live: live, started: started, lastLineAt: started}
}

// line is one permanent output line and how it is printed
type line struct {
	text  string
	style lineStyle
}

type lineStyle int

const (
	plainLine lineStyle = iota
	warningLine
	successLine
)

// print prints permanent lines, above the spinner line if there is one
func (w *deployWatch) print(lines ...line) {
	w.lastLineAt = w.now()

	// with --output json warnings go to stderr and plain lines to stdout:
	// a block keeps to the stream of its first line
	sameStream := len(lines) > 1 && w.shell.IsJSONOutput()

	out := func() {
		for _, l := range lines {
			if sameStream {
				l.style = lines[0].style
			}

			switch l.style {
			case warningLine:
				w.shell.Warning(l.text)
			case successLine:
				w.shell.Success(l.text)
			default:
				w.shell.Println(l.text)
			}
		}
	}

	if w.live != nil {
		w.live.Above(out)
		return
	}

	out()
}

// warning prints a warning above the spinner line
func (w *deployWatch) warning(text string) {
	w.print(line{text, warningLine})
}

// update renders a status just fetched
func (w *deployWatch) update(status *api.DeployStatusResponse) {
	if w.lastStatus != status.Status {
		w.lastStatus = status.Status
		w.print(line{"  > deploy: " + status.Status, plainLine})
	}

	progress := status.Progress
	if progress == nil {
		// a panel that does not report progress: nothing else to say
		return
	}

	now := w.now()

	if w.onDeadline != nil && progress.DeadlineAt != "" {
		w.onDeadline(progress.DeadlineAt, panelNow(status), now)
	}

	if isFinalDeployStatus(status.Status) {
		// how it ended is told by the outcome itself
		return
	}

	elapsed := clock(now.Sub(w.started))

	if progress.Step != "" && progress.Step != w.lastStep {
		w.lastStep = progress.Step
		w.print(line{fmt.Sprintf("  > %s %s", elapsed, stepPhrase(progress)), plainLine})
	}

	w.stateLines(progress, elapsed, now)

	if w.live != nil {
		w.live.SetText(liveText(progress, elapsed))
		return
	}

	if now.Sub(w.lastLineAt) >= deployHeartbeatInterval {
		w.print(line{fmt.Sprintf("  … %s still %s", elapsed, heartbeatText(progress)), plainLine})
	}
}

// stateLines prints a line when the deploy gets slow, the block explaining
// a stall once per stall, and a line when that stall ends
func (w *deployWatch) stateLines(p *api.DeployProgress, elapsed string, now time.Time) {
	key := stallKey(p)

	if w.stallShown != "" && w.recovered != w.stallShown && !p.IsStalled() {
		w.recovered = w.stallShown
		w.print(line{fmt.Sprintf("  ✓ %s %s", elapsed, recoveredText(p)), successLine})
	}

	switch {
	case p.IsStalled():
		if key != w.stallShown {
			w.stallShown = key
			w.print(stallBlock(p, elapsed, now)...)
		}
	case p.State == "slow" && w.lastState != "slow":
		w.print(line{fmt.Sprintf("  ! %s %s", elapsed, slowText(p)), warningLine})
	}

	w.lastState = p.State
}

// stallKey tells one stall from another
func stallKey(p *api.DeployProgress) string {
	if !p.IsStalled() {
		return ""
	}

	if p.Stall == nil {
		return "stalled"
	}

	return strings.Join([]string{p.Stall.Since, p.Stall.Side, p.Stall.Reason}, "|")
}

// stallBlock explains a stall: what happened, on whose side, what can be
// done about it and until when Kool.dev Cloud keeps trying. It never puts
// a cluster stall on the app nor on Kool.dev Cloud.
func stallBlock(p *api.DeployProgress, elapsed string, now time.Time) []line {
	stall := p.Stall
	if stall == nil {
		stall = &api.DeployStall{}
	}

	var (
		lines   []line
		message = panelText(stall.Message)
		sub     = func(text string) {
			if text != "" {
				lines = append(lines, line{"      " + text, plainLine})
			}
		}
	)

	switch stall.Side {
	case "app":
		// the cluster answers, the app does not become ready
		headline := fmt.Sprintf("  ! %s no progress for %s", elapsed, duration(stall.Seconds))
		if message != "" {
			headline += ": " + message
		}

		lines = append(lines, line{headline, warningLine})
		if stall.Readings != "" {
			sub("Readings: " + panelText(stall.Readings))
		}
		sub("See: kool cloud logs " + stalledService(p))

		return lines

	case "kool":
		headline := fmt.Sprintf("  ✗ %s STUCK: this is on Kool's side, not your app.", elapsed)
		if at := clockOfDay(stall.KoolTeamNotifiedAt); at != "" {
			headline += " The Kool team was alerted at " + at + "."
		}

		lines = append(lines, line{headline, warningLine})
		sub(message)
		sub("Nothing to do on your end.")
		sub(waitingText(p.DeadlineAt, now))

		return lines

	case "cluster":
		lines = append(lines, line{fmt.Sprintf("  ✗ %s STUCK: the cluster stopped answering. Your app is not the cause.", elapsed), warningLine})

	default:
		lines = append(lines, line{fmt.Sprintf("  ✗ %s STUCK: the deploy is not moving.", elapsed), warningLine})
	}

	sub(message)
	if stall.Readings != "" {
		sub("Readings: " + panelText(stall.Readings))
	}

	for i, fix := range fixTexts(stall) {
		if i == 0 {
			sub("Fix:     " + fix)
		} else {
			sub("         " + fix)
		}
	}

	sub(waitingText(p.DeadlineAt, now))
	sub(notifiedText(stall))

	return lines
}

// fixTexts says how a stall can be fixed: the action on the deploy page,
// then the command to run on the node
func fixTexts(stall *api.DeployStall) (fixes []string) {
	if stall.Action != nil && strings.TrimSpace(stall.Action.URL) != "" {
		label := panelText(stall.Action.Label)
		if label == "" {
			label = "See"
		}

		fixes = append(fixes, label+": "+panelText(stall.Action.URL))
	}

	if command := panelText(stall.FixCommand); command != "" {
		if len(fixes) > 0 {
			fixes = append(fixes, "or on the node: "+command)
		} else {
			fixes = append(fixes, "on the node: "+command)
		}
	}

	return
}

// waitingText says until when Kool.dev Cloud keeps trying
func waitingText(deadlineAt string, now time.Time) string {
	const safe = " Ctrl-C is safe: the deploy continues without you."

	deadline, err := time.Parse(time.RFC3339, strings.TrimSpace(deadlineAt))
	if err != nil {
		return "Waiting: Kool keeps trying." + safe
	}

	until := "Waiting: Kool keeps trying until " + deadline.UTC().Format("15:04") + " UTC"

	switch left := deadline.Sub(now); {
	case left <= 0:
		return until + "." + safe
	case left < time.Minute:
		return until + " (less than a minute left)." + safe
	default:
		return fmt.Sprintf("%s (%dm left).%s", until, int(left/time.Minute), safe)
	}
}

// notifiedText says who was told about the stall
func notifiedText(stall *api.DeployStall) string {
	team, kool := stall.TeamNotifiedAt != "", stall.KoolTeamNotifiedAt != ""

	switch {
	case team && kool:
		return "The team and the Kool team have been notified."
	case team:
		return "The team has been notified."
	case kool:
		return "The Kool team has been notified."
	}

	return ""
}

// recoveredText says a stall ended
func recoveredText(p *api.DeployProgress) string {
	var side string
	var seconds int
	if p.Stall != nil {
		side, seconds = p.Stall.Side, p.Stall.Seconds
	}

	text := "the deploy is moving again"
	switch side {
	case "cluster":
		text = "the cluster is answering again"
	case "app":
		text = "the rollout is moving again"
	}

	if seconds > 0 {
		text += fmt.Sprintf(" (stuck for %s)", duration(seconds))
	}

	return text
}

// slowText says the current step takes longer than usual
func slowText(p *api.DeployProgress) string {
	step := stepPhrase(p)

	text := "slower than usual: still " + step + "."
	if p.ExpectedSeconds != nil && *p.ExpectedSeconds > 0 {
		text = fmt.Sprintf("slower than usual: %s usually takes under %s here.", step, duration(*p.ExpectedSeconds))
	}

	if pods := podsText(p.Pods, lineSeparator); pods != "" {
		text += " Now: " + pods + "."
	}

	return text
}

const (
	// liveSeparator separates the parts of the spinner line: ASCII, as the
	// spinner takes every byte for a column
	liveSeparator = " | "
	// lineSeparator separates the parts of a permanent line
	lineSeparator = " · "
)

// liveText is the spinner line: the step, its pods and the time since the
// deploy started, or for how long and why it is stuck
func liveText(p *api.DeployProgress, elapsed string) string {
	if p.IsStalled() {
		return strings.Join([]string{stuckText(p), stallReasonText(p.Stall), elapsed}, liveSeparator)
	}

	parts := []string{stepPhrase(p)}
	switch p.State {
	case "slow":
		parts[0] += " (slow)"
	case "recovering":
		parts[0] += " (recovering)"
	}

	if pods := podsText(p.Pods, liveSeparator); pods != "" {
		parts = append(parts, pods)
	}

	return strings.Join(append(parts, elapsed), liveSeparator)
}

// heartbeatText says what the deploy is still doing
func heartbeatText(p *api.DeployProgress) string {
	if p.IsStalled() {
		return fmt.Sprintf("%s (%s: %s)", stepPhrase(p), stuckText(p), stallReasonText(p.Stall))
	}

	if pods := podsText(p.Pods, lineSeparator); pods != "" {
		return fmt.Sprintf("%s (%s)", stepPhrase(p), pods)
	}

	return stepPhrase(p)
}

// stuckText says for how long the deploy is stuck
func stuckText(p *api.DeployProgress) string {
	if p.Stall != nil && p.Stall.Seconds > 0 {
		return "stuck " + duration(p.Stall.Seconds)
	}

	return "stuck"
}

// stallReasonTexts are the few words saying why a deploy is stuck
var stallReasonTexts = map[string]string{
	"cluster_api_unreachable": "cluster not answering",
	"node_overloaded":         "node overloaded",
	"control_plane_down":      "control plane down",
	"api_unhealthy":           "cluster API unhealthy",
	"node_not_ready":          "node not ready",
	"cluster_unreachable":     "cluster unreachable",
	"rollout_no_progress":     "no rollout progress",
	"fleet_unreachable":       "clusters unreachable",
	"worker_wait":             "waiting for a deploy worker",
	"worker_lost":             "deploy worker lost",
}

// stallReasonText says in a few words why the deploy is stuck
func stallReasonText(stall *api.DeployStall) string {
	if stall != nil {
		if text, known := stallReasonTexts[stall.Reason]; known {
			return text
		}
	}

	return "not moving"
}

// stepTexts name the deploy steps for panels that do not label them
var stepTexts = map[string]string{
	"queued":   "queued",
	"connect":  "connecting",
	"prepare":  "preparing",
	"dry_run":  "dry run",
	"rollout":  "rolling out",
	"finalize": "finalizing",
}

// stepPhrase names the current step in lower case ("rolling out")
func stepPhrase(p *api.DeployProgress) string {
	if label := panelText(p.StepLabel); label != "" {
		return lowerFirst(label)
	}

	if text, known := stepTexts[p.Step]; known {
		return text
	}

	if step := panelText(strings.ReplaceAll(p.Step, "_", " ")); step != "" {
		return step
	}

	return "deploying"
}

// podsText counts the ready pods of each service, by name:
// "app 1/2 ready · worker 1/1"
func podsText(pods map[string]api.DeployServicePods, separator string) string {
	names := make([]string, 0, len(pods))
	for name := range pods {
		names = append(names, name)
	}
	sort.Strings(names)

	parts := make([]string, 0, len(names))
	for i, name := range names {
		text := fmt.Sprintf("%s %d/%d", panelText(name), pods[name].Ready, pods[name].Desired)
		if i == 0 {
			text += " ready"
		}

		parts = append(parts, text)
	}

	return strings.Join(parts, separator)
}

// stalledService names the first service with pods not ready, for the
// logs command to look at
func stalledService(p *api.DeployProgress) string {
	names := make([]string, 0, len(p.Pods))
	for name, pods := range p.Pods {
		if pods.Ready < pods.Desired {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	if len(names) > 0 {
		if name := panelText(names[0]); name != "" && !strings.ContainsAny(name, " \t") {
			return name
		}
	}

	return "SERVICE"
}

// panelText makes text from Kool.dev Cloud fit a single output line, with
// credentials redacted
func panelText(text string) string {
	return redact.Text(strings.Join(strings.Fields(text), " "))
}

// lowerFirst lowers the first letter of a label, unless it starts an
// acronym ("API ...")
func lowerFirst(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if size == len(text) {
		return string(unicode.ToLower(first))
	}

	if next, _ := utf8.DecodeRuneInString(text[size:]); unicode.IsUpper(next) {
		return text
	}

	return string(unicode.ToLower(first)) + text[size:]
}

// clock formats the time since the deploy started: 0:52, 12:05, 1:02:03
func clock(d time.Duration) string {
	seconds := int(d / time.Second)
	if seconds < 0 {
		seconds = 0
	}

	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}

	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// duration formats a number of seconds: 45s, 4m, 1m14s, 1h02m
func duration(seconds int) string {
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", max(seconds, 0))
	case seconds < 3600 && seconds%60 == 0:
		return fmt.Sprintf("%dm", seconds/60)
	case seconds < 3600:
		return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
	}

	return fmt.Sprintf("%dh%02dm", seconds/3600, seconds/60%60)
}

// clockOfDay formats a time from Kool.dev Cloud as 10:04 UTC; "" when it
// is not a time
func clockOfDay(at string) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(at))
	if err != nil {
		return ""
	}

	return t.UTC().Format("15:04") + " UTC"
}

// deployWaitTimer ends the wait for a deploy: after the timeout the user
// set, or else after the default timeout, which the deadline Kool.dev Cloud
// reports for the deploy (plus deployDeadlineGrace) can only extend
type deployWaitTimer struct {
	mu       sync.Mutex
	timer    *time.Timer
	fixed    bool
	floor    time.Time
	deadline string
	wait     time.Duration
}

// newDeployWaitTimer starts the timer at now; a fixed one never follows
// the panel
func newDeployWaitTimer(wait time.Duration, fixed bool, now time.Time) *deployWaitTimer {
	return &deployWaitTimer{timer: time.NewTimer(wait), fixed: fixed, floor: now.Add(wait), wait: wait}
}

// C fires once waiting ends
func (t *deployWaitTimer) C() <-chan time.Time {
	return t.timer.C
}

// follow waits, from now, until deployDeadlineGrace past the deadline
// Kool.dev Cloud reports, counted on its own clock (panelNow, when known),
// but never less than what is left of the default timeout, nor more than
// deployDeadlineMaxExtension past it
func (t *deployWaitTimer) follow(deadlineAt string, panelNow, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.fixed || deadlineAt == t.deadline {
		return
	}

	deadline, err := time.Parse(time.RFC3339, strings.TrimSpace(deadlineAt))
	if err != nil {
		return
	}

	t.deadline = deadlineAt

	// never shorter than the default timeout, nor absurdly longer
	floor := max(t.floor.Sub(now), 0)
	t.wait = min(max(untilPanelDeadline(deadline, panelNow, now), floor), floor+deployDeadlineMaxExtension)
	t.timer.Reset(t.wait)
}

// stop stops the timer
func (t *deployWaitTimer) stop() {
	t.timer.Stop()
}

// untilPanelDeadline is how long to wait from now for a deploy that
// Kool.dev Cloud gives up on at deadline: deployDeadlineGrace past it,
// what is left of it counted on the panel's clock (panelNow) when known,
// so a clock that is off here does not change it
func untilPanelDeadline(deadline, panelNow, now time.Time) time.Duration {
	if panelNow.IsZero() {
		panelNow = now
	}

	return max(deadline.Sub(panelNow), 0) + deployDeadlineGrace
}

// panelNow is the time on Kool.dev Cloud's clock when it answered with the
// status: when the deploy started plus its elapsed time; zero when either
// is unknown
func panelNow(status *api.DeployStatusResponse) time.Time {
	if status.Progress == nil || !status.Progress.HasElapsed {
		return time.Time{}
	}

	started, err := time.Parse(time.RFC3339, strings.TrimSpace(status.StartedAt))
	if err != nil {
		return time.Time{}
	}

	return started.Add(time.Duration(max(status.Progress.ElapsedSeconds, 0)) * time.Second)
}
