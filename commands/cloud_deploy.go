package commands

import (
	"context"
	"errors"
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/redact"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/api"
	"kool-dev/kool/services/cloud/setup"
	"kool-dev/kool/services/tgz"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

// KoolCloudDeployFlags holds the flags for the kool cloud deploy command
type KoolCloudDeployFlags struct {
	// Token              string   // env: KOOL_API_TOKEN
	// DeployDomain       string   // env: KOOL_DEPLOY_DOMAIN
	Timeout            uint     // env: KOOL_API_TIMEOUT
	WwwRedirect        bool     // env: KOOL_DEPLOY_WWW_REDIRECT
	DeployDomainExtras []string // env: KOOL_DEPLOY_DOMAIN_EXTRAS
	Platform           string   // platform for docker build, e.g. linux/amd64
	NoCache            bool     // build every layer again
	UseBuild           string   // id of an earlier kool cloud build whose images to deploy
	// Cluster            string // env: KOOL_DEPLOY_CLUSTER
}

// KoolDeploy holds handlers and functions for using Deploy API
type KoolDeploy struct {
	DefaultKoolService

	cloud       *Cloud
	setupParser setup.CloudSetupParser
	flags       *KoolCloudDeployFlags
	env         environment.EnvStorage
	cloudConfig *cloud.DeployConfig

	// images are the images the deploy runs, once built
	images api.DeployImages

	// startedAt is when the deploy started rolling out
	startedAt time.Time

	// watchSync applies the watch block of kool.cloud.yml once the deploy
	// is live; nil skips it
	watchSync WatchConfigSyncer
}

// NewDeployCommand initializes new kool deploy Cobra command
func NewDeployCommand(deploy *KoolDeploy) (cmd *cobra.Command) {
	cmd = &cobra.Command{
		Use:   "deploy",
		Short: "Deploy this app to a Kool.dev Cloud environment",
		Long: `Deploy a local application to a Kool.dev Cloud environment.

Images are built on this machine for the CPU architecture of the cluster
being deployed to, which Kool.dev Cloud reports: linux/amd64 on the shared
cloud, and linux/amd64 or linux/arm64 on your own cluster. When it does not
report one, images are built for linux/amd64. --platform builds for another
platform (linux/arm64, or just arm64), and Kool.dev Cloud refuses it before
the build when the cluster cannot run it. A comma-separated list
(linux/amd64,linux/arm64) is passed to docker as it is, to build a
multi-platform image; it is not checked against the cluster.

Building for an architecture other than this machine's runs under emulation
(QEMU), which is slow, and some JavaScript bundlers (Next.js Turbopack,
esbuild, Rolldown) can crash under it. Build architecture-independent output
in a stage running natively, and only install native dependencies in the
final stage (FROM --platform=$BUILDPLATFORM needs BuildKit, Docker's default
builder since Docker 23):

    FROM --platform=$BUILDPLATFORM node:24-slim AS build
    WORKDIR /app
    COPY . .
    RUN npm ci && npm run build

    FROM node:24-slim
    WORKDIR /app
    COPY package*.json ./
    RUN npm ci --omit=dev
    COPY --from=build /app/dist ./dist`,
		Example: `kool cloud deploy
kool cloud deploy --domain app.example.com --www-redirect
kool cloud deploy --use-build=123 --json`,
		RunE: DefaultCommandRunFunction(deploy),
		Args: cobra.NoArgs,

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().StringArrayVarP(&deploy.flags.DeployDomainExtras, "domain-extra", "", []string{}, "List of extra domain aliases")
	cmd.Flags().BoolVarP(&deploy.flags.WwwRedirect, "www-redirect", "", false, "Redirect www to non-www domain")
	cmd.Flags().UintVarP(&deploy.flags.Timeout, "timeout", "", 0, "Timeout in minutes for waiting the deployment to finish (default: 15 minutes, or longer when Kool.dev Cloud reports a later deadline for the deploy)")
	cmd.Flags().BoolVarP(&deploy.flags.NoCache, "no-cache", "", false, "Build every image layer again, without importing the build cache (the cache is still saved for the next build)")
	cmd.Flags().StringVarP(&deploy.flags.UseBuild, "use-build", "", "", "Deploy the images of an earlier 'kool cloud build' (its build id) instead of building them now")
	cmd.Flags().StringVarP(&deploy.flags.Platform, "platform", "", "", "Platform to build images for, such as linux/arm64, or a comma-separated list for a multi-platform image (default: the cluster's architecture, or linux/amd64 when Kool.dev Cloud does not report it)")

	return
}

// NewKoolDeploy creates a new pointer with default KoolDeploy service dependencies.
func NewKoolDeploy(cloud *Cloud) *KoolDeploy {
	env := environment.NewEnvStorage()
	return &KoolDeploy{
		*newDefaultKoolService(),
		cloud,
		setup.NewDefaultCloudSetupParser(env.Get("PWD")),
		&KoolCloudDeployFlags{},
		env,
		nil,
		nil,
		time.Time{},
		api.NewWatch(),
	}
}

// Execute runs the deploy logic.
func (d *KoolDeploy) Execute(args []string) (err error) {
	var (
		filename      string
		deployCreated *api.DeployCreateResponse
		isVerbose     = d.env.IsTrue("KOOL_VERBOSE")

		deployer = cloud.NewDeployer()
	)

	d.Shell().Info("Load and validate config files...")

	if err = d.loadAndValidateConfig(); err != nil {
		return
	}

	// the platform asked for, as linux/<arch>, or the list of them for a
	// multi-platform build; "" when none was
	var requestedPlatform string
	if requestedPlatform, err = normalizePlatformFlag(d.flags.Platform); err != nil {
		return
	}

	d.Shell().Info("Create release file...")
	if filename, err = d.createReleaseFile(); err != nil {
		return
	}
	defer d.cleanupReleaseFile(filename)

	// Kool.dev Cloud checks the platform against the cluster and validates
	// kool.cloud.yml here, before anything builds: "auto" tells it the build
	// follows the platform it returns (a multi-platform build is not sent,
	// see platformField), and a config that would fail later is refused now,
	// with every error and the line it is on (see api.ErrAPI)
	if d.flags.UseBuild != "" && requestedPlatform != "" {
		err = fmt.Errorf("--platform cannot be used with --use-build: the build already chose the platform")
		return
	}

	step := startStep(d.Shell(), "Creating deploy")

	// before anything is created: a Kool.dev Cloud that knows builds, and a
	// build it can deploy
	var useBuild *api.BuildShowResponse
	if d.flags.UseBuild != "" {
		if useBuild, err = checkUseBuild(d.flags.UseBuild); err != nil {
			step.Fail("Could not create the deploy")
			return
		}
	}

	deployCreated, err = deployer.CreateDeploy(filename, platformField(requestedPlatform), d.flags.UseBuild)
	if err != nil {
		// a login creating a new environment: pick its project, and retry
		if picked, pickErr := pickLoginTarget(d.Shell(), err, step.Stop); pickErr != nil {
			return pickErr
		} else if picked {
			step = startStep(d.Shell(), "Creating deploy")
			deployCreated, err = deployer.CreateDeploy(filename, platformField(requestedPlatform), d.flags.UseBuild)
		}
	}

	if err != nil {
		step.Fail("Could not create the deploy")

		// a panel that validates the config lists everything itself
		if !listsConfigIssues(err) {
			d.printLocalWarnings()
		}

		err = apiErrorWithFields(err)
		return
	}
	step.Done("Deploy created")
	if os.Getenv("KOOL_MCP_DEPLOY") == "1" {
		// The parent may stop waiting before we produce the final JSON.
		_, _ = fmt.Fprintf(os.Stderr, "\nKOOL_DEPLOY_ID=%d\n", deployCreated.Deploy.ID)
	}

	d.printDeployWarnings(deployCreated)

	if deployCreated.LogsUrl != "" {
		d.Shell().Info("Logs available at: ", d.Shell().Copyable(deployCreated.LogsUrl))
	}

	// what the images are built for: --platform, else the cluster's own
	// architecture as Kool.dev Cloud reports it, else linux/amd64
	platform := d.buildPlatform(requestedPlatform, deployCreated)

	// pings the deploy while the images build; stopped once they are built,
	// and on every way out of here
	stopPing := d.pingWhileBuilding(deployPingInterval, func() error {
		_, pingErr := deployer.PingDeploy(deployCreated)
		return pingErr
	}, isVerbose)
	defer stopPing()

	var (
		reported *api.DeployErrorResponse
		images   api.DeployImages
	)

	if d.flags.UseBuild != "" {
		// a Kool.dev Cloud that does not know builds ignored use_build and
		// waits for this deploy's own images: starting it would deploy
		// images nobody pushed
		if deployCreated.UsedBuild == nil {
			err = fmt.Errorf("this Kool.dev Cloud does not support --use-build yet: deploy without it")
			reported, _ = deployer.BuildError(deployCreated, err)
			return
		}

		// the build's images, which Kool.dev Cloud recorded with it
		d.Shell().Info("Deploying the images of build ", d.flags.UseBuild, ": nothing to build.")
		d.usedBuildTip(deployCreated, useBuild)

		// what the deploy runs of the build, as Kool.dev Cloud recorded it
		images = api.DeployImages{}
		buildImages := deployCreated.UsedBuild.Images
		if len(buildImages) == 0 && useBuild != nil {
			buildImages = useBuild.Images
		}
		for service, image := range buildImages {
			images[service] = image
		}

		d.resolveNamedImages(images)
		d.images = images
	} else {
		if images, err = d.buildImages(cloud.TargetFromDeploy(deployCreated), platform, func(buildErr error) (reportErr error) {
			reported, reportErr = deployer.BuildError(deployCreated, buildErr)
			return
		}); err != nil {
			err = buildFailedError(err, reported, deployCreated.LogsUrl)
			return
		}

		d.resolveNamedImages(images)
		d.images = images
	}

	// ends ping
	stopPing()

	step = startStep(d.Shell(), "Starting deploy")
	if _, err = deployer.StartDeploy(deployCreated, images); err != nil {
		step.Fail("Could not start the deploy")
		return
	}
	step.Done("Deploy started")
	d.startedAt = time.Now()

	// from here on the deploy rolls out on Kool.dev Cloud whether this process
	// stays or not, so an interrupt must not end it as if the deploy failed
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupted)

	// waits until the deadline Kool.dev Cloud reports for the deploy, unless
	// a timeout was set (--timeout or KOOL_API_TIMEOUT)
	waitTimeout, fixedTimeout := d.deployWaitTimeout()
	waitTimer := newDeployWaitTimer(waitTimeout, fixedTimeout, time.Now())
	defer waitTimer.stop()

	// polling stops, with its sleep and status request, as soon as waiting
	// ends: this command may run inside another kool command, which must not
	// get status lines after it
	polling, stopPolling := context.WithCancel(context.Background())
	defer stopPolling()

	// the spinner line tells how the deploy goes, in a terminal; without
	// one, lines on every change and a heartbeat do
	var live liveLine
	spinner := newSpinnerLine(d.Shell(), "Deploying")
	if spinner != nil {
		live = spinner
	}

	watch := newDeployWatch(d.Shell(), time.Now, live)
	watch.onDeadline = waitTimer.follow

	var finishes = make(chan deployWaitResult, 1)

	go func(deployCreated *api.DeployCreateResponse, finishes chan deployWaitResult) {
		var result deployWaitResult

		result.status, result.err = d.pollDeployStatus(polling, func() (*api.DeployStatusResponse, error) {
			return checkDeployStatus(polling, deployCreated)
		}, func(wait time.Duration) {
			sleepContext(polling, wait)
		}, watch)

		finishes <- result
	}(deployCreated, finishes)

	err = d.waitDeploy(deployCreated, finishes, waitTimer.C(), interrupted, func(bool) {
		stopPolling()

		if spinner != nil {
			spinner.Stop()
		}
	})

	return
}

// deployWaitTimeout is how long to wait for a started deploy to finish, and
// whether the user set it (--timeout, or KOOL_API_TIMEOUT in minutes): only
// the default follows the deadline Kool.dev Cloud reports for the deploy
func (d *KoolDeploy) deployWaitTimeout() (timeout time.Duration, fixed bool) {
	if d.flags.Timeout > 0 {
		return time.Duration(d.flags.Timeout) * time.Minute, true
	}

	if min, err := strconv.Atoi(d.env.Get("KOOL_API_TIMEOUT")); err == nil {
		return time.Duration(min) * time.Minute, true
	}

	return deployDefaultWaitTimeout, false
}

// deployPingInterval is how often the deploy is pinged while images build
const deployPingInterval = 30 * time.Second

// pingWhileBuilding pings the deploy every interval, telling Kool.dev Cloud
// the CLI is still building its images, until the returned stop is called.
// stop waits for a ping under way to end, so nothing is printed after it,
// and may be called more than once. A failed ping is only printed: it never
// becomes the outcome of the deploy.
func (d *KoolDeploy) pingWhileBuilding(interval time.Duration, ping func() error, isVerbose bool) (stop func()) {
	var (
		done     = make(chan struct{})
		ended    = make(chan struct{})
		stopOnce sync.Once
	)

	go func() {
		defer close(ended)

		timer := time.NewTimer(interval)
		defer timer.Stop()

		for {
			select {
			case <-done:
				if isVerbose {
					progress(d.Shell(), " - ending deploy ping routine")
				}
				return
			case <-timer.C:
			}

			select {
			case <-done:
				// stopped as the wait ended
				continue
			default:
			}

			if isVerbose {
				progress(d.Shell(), " - going to ping API while local build runs")
			}

			if pingErr := ping(); pingErr != nil {
				d.Shell().Error(pingErr)
			}

			timer.Reset(interval)
		}
	}()

	return func() {
		stopOnce.Do(func() { close(done) })
		<-ended
	}
}

// waitDeploy waits for whichever comes first: the deploy to finish, the
// timeout or the CLI being interrupted, stopping the loading indicator
// before printing the outcome; succeeded tells whether the deploy is live
func (d *KoolDeploy) waitDeploy(deployCreated *api.DeployCreateResponse, finishes <-chan deployWaitResult, timeout <-chan time.Time, interrupted <-chan os.Signal, stopLoading func(succeeded bool)) (err error) {
	select {
	case result := <-finishes:
		stopLoading(result.err == nil && result.status.Status == "success")

		if result.err != nil {
			err = withDeployLogs(result.err, deployCreated.LogsUrl)
			return
		}

		if result.status.Status != "success" {
			err = deployFailedError(result.status, deployCreated.LogsUrl)
			return
		}

		d.printDeploySummary(deployCreated)

		// the deploy is live: whatever happens to Kool Watch, it succeeded
		watched := d.syncWatch(interrupted)

		if d.Shell().IsJSONOutput() {
			err = printJSONResult(d.Shell(), deployResultJSON{
				Status:      "success",
				DeployID:    deployCreated.Deploy.ID,
				Environment: deployCreated.Deploy.Environment.Name,
				URL:         deployCreated.Deploy.Url,
				LogsURL:     deployCreated.LogsUrl,
				Images:      d.images,
				BuildID:     d.flags.UseBuild,
				Watch:       watched,
			})
		}

	case <-timeout:
		stopLoading(false)
		err = deployWaitTimeoutError(deployCreated)

	case sig := <-interrupted:
		stopLoading(false)
		err = deployInterruptedError(deployCreated, sig)
	}

	return
}

// printDeploySummary tells a deploy is live, in one block: how long it
// took, where the environment is and where its logs are. "Deploy finished"
// is kept word for word: agents' instructions look for it.
func (d *KoolDeploy) printDeploySummary(deployCreated *api.DeployCreateResponse) {
	headline := ui.DefaultSymbols().Success + " Deploy finished: " + deployCreated.Deploy.Environment.Name
	if !d.startedAt.IsZero() {
		headline += " (" + ui.Clock(time.Since(d.startedAt)) + ")"
	}

	d.Shell().Success(headline)

	if url := strings.TrimSpace(deployCreated.Deploy.Url); url != "" {
		progress(d.Shell(), "  Access your environment at:", d.Shell().Copyable(url))
	}

	if logs := strings.TrimSpace(deployCreated.LogsUrl); logs != "" {
		progress(d.Shell(), "  Deploy logs:", d.Shell().Copyable(logs))
	}
}

// deployResultJSON is what a successful deploy prints on stdout with
// --output json
type deployResultJSON struct {
	Status      string `json:"status"`
	DeployID    int    `json:"deploy_id"`
	Environment string `json:"environment"`
	URL         string `json:"url"`
	LogsURL     string `json:"logs_url,omitempty"`
	// Images the deploy runs, by service: what kool built, or the build it
	// reused (build_id), with their digests
	Images  api.DeployImages `json:"images,omitempty"`
	BuildID string           `json:"build_id,omitempty"`
	// Watch is what became of the watch block of kool.cloud.yml; left out
	// when the file has none
	Watch *watchSyncResult `json:"watch,omitempty"`
}

// deployInterruptedError tells that the CLI stopped waiting for a deploy that
// was already started: the deploy is neither cancelled nor reported as failed,
// it keeps rolling out on Kool.dev Cloud. The exit code follows the shell
// convention for a process ended by a signal (130 for SIGINT).
func deployInterruptedError(deployCreated *api.DeployCreateResponse, sig os.Signal) error {
	var msg strings.Builder

	fmt.Fprintf(&msg, "interrupted (%s) while waiting for deploy %d to finish.\n", sig, deployCreated.Deploy.ID)
	msg.WriteString("The deploy was already started: it keeps rolling out on Kool.dev Cloud and was neither cancelled nor reported as failed.\n")

	if deployCreated.LogsUrl != "" {
		fmt.Fprintf(&msg, "Check how it goes at: %s\n", deployCreated.LogsUrl)
	}

	msg.WriteString("Once it is live, see your services logs with: kool cloud logs SERVICE")

	code := 130
	if s, isSyscall := sig.(syscall.Signal); isSyscall {
		code = 128 + int(s)
	}

	return shell.ErrExitable{Err: errors.New(msg.String()), Code: code}
}

// deployWaitTimeoutError tells that the CLI stopped waiting for a deploy
// that may still be running on Kool.dev Cloud, and where to watch it
func deployWaitTimeoutError(deployCreated *api.DeployCreateResponse) error {
	msg := "timeout waiting deploy to finish: this only stopped waiting; the deploy may still be running on Kool.dev Cloud, and was neither cancelled nor reported as failed."

	if deployCreated.LogsUrl != "" {
		msg += " Its logs page shows how it ends."
	}

	return withFailureFields(withDeployLogs(errors.New(msg), deployCreated.LogsUrl), "", "", "", deployCreated.LogsUrl)
}

const (
	// deployStatusPollInterval is the wait between deploy status checks
	deployStatusPollInterval = 2 * time.Second
	// deployStatusMaxAttempts is how many failed status checks in a row we take before giving up
	deployStatusMaxAttempts = 5
	// deployStatusMaxBackoff caps the wait before retrying a failed status check
	deployStatusMaxBackoff = 10 * time.Second
	// deployStatusRequestTimeout is how long a single status check may take
	deployStatusRequestTimeout = 30 * time.Second
)

// deployWaitResult holds the outcome of waiting for a deploy to finish
type deployWaitResult struct {
	status *api.DeployStatusResponse
	err    error
}

// isFinalDeployStatus tells whether the deploy is done, either successfully or not
func isFinalDeployStatus(status string) bool {
	return status == "success" || status == "failed" || status == "timedout" || status == "cancelled"
}

// pollDeployStatus checks the deploy status until it reaches a final state,
// rendering each one through watch (nil: plain lines, see deployWatch). A
// failed check is retried with a short backoff, giving up after
// deployStatusMaxAttempts failures in a row. Once ctx is done it stops and
// prints nothing else, returning ctx's error.
func (d *KoolDeploy) pollDeployStatus(ctx context.Context, fetch func() (*api.DeployStatusResponse, error), wait func(time.Duration), watch *deployWatch) (status *api.DeployStatusResponse, err error) {
	var (
		current  *api.DeployStatusResponse
		failures int
		backoff  = deployStatusPollInterval
	)

	if watch == nil {
		watch = newDeployWatch(d.Shell(), time.Now, nil)
	}

	for ctx.Err() == nil {
		if current, err = fetch(); ctx.Err() != nil {
			// waiting ended during the check
			break
		}

		if err != nil {
			if failures++; failures >= deployStatusMaxAttempts {
				err = fmt.Errorf("failed checking deploy status %d times in a row: %s", failures, strings.TrimSpace(err.Error()))
				return
			}

			watch.warning(fmt.Sprintf("  > could not check deploy status (attempt %d of %d), retrying in %s: %s", failures, deployStatusMaxAttempts, backoff, strings.TrimSpace(err.Error())))
			wait(backoff)

			if backoff *= 2; backoff > deployStatusMaxBackoff {
				backoff = deployStatusMaxBackoff
			}
			continue
		}

		failures, backoff, status = 0, deployStatusPollInterval, current

		watch.update(status)

		if isFinalDeployStatus(status.Status) {
			return
		}

		wait(deployStatusPollInterval)
	}

	err = ctx.Err()
	return
}

// checkDeployStatus fetches the deploy status once, giving up after
// deployStatusRequestTimeout or as soon as ctx is done
func checkDeployStatus(ctx context.Context, deployCreated *api.DeployCreateResponse) (*api.DeployStatusResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, deployStatusRequestTimeout)
	defer cancel()

	check := api.NewDeployStatus(deployCreated)
	check.SetContext(ctx)

	return check.Run()
}

// sleepContext waits for the given duration, or less if ctx is done first
func sleepContext(ctx context.Context, wait time.Duration) {
	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// deployFailedError explains why a deploy did not succeed, with the reason
// reported by Kool.dev Cloud, its error code and the page on how to fix it,
// and where to find the full logs. When Kool.dev Cloud tells the failure is
// on the cluster's side or on its own, that comes first, and its reason
// follows, labelled: "Helm:" for the cluster's side (Helm's own words),
// "Error:" for Kool's. The reason, hint and detail are
// redacted, as they may quote the app's own output.
func deployFailedError(status *api.DeployStatusResponse, logsURL string) error {
	msg := "deploy failed"
	if status.Status == "timedout" {
		msg = "deploy timed out"
	}

	side := strings.TrimSpace(status.Side)
	if status.IsCancelled() {
		msg, side = "deploy cancelled", ""
	}

	reason := redact.Text(strings.TrimSpace(status.Error))

	switch side {
	case "cluster":
		// nobody's fault: neither the app's nor a Kool.dev Cloud outage
		if strings.TrimSpace(status.Code) == "cluster-unreachable" {
			// Kool.dev Cloud could not reach it at all
			msg += ": the cluster could not be reached. Your app is not the cause."
		} else {
			msg += ": the cluster stopped answering during the release. Your app is not the cause."
		}
		msg += stallLines(status.Progress, side)
		msg += runningCheckLine(status, logsURL)
		if reason != "" {
			msg += "\nHelm: " + reason
		}

	case "kool":
		msg += " on Kool's side."
		msg += stallLines(status.Progress, side)
		msg += runningCheckLine(status, logsURL)
		if reason != "" {
			// Kool.dev Cloud's own words, not Helm's
			msg += "\nError: " + reason
		}

	default:
		if reason != "" {
			msg += ": " + reason
		}
		msg += runningCheckLine(status, logsURL)
	}

	if hint := strings.TrimSpace(status.Hint); hint != "" {
		msg += "\nHint: " + redact.Text(hint)
	}

	if detail := strings.TrimSpace(status.Detail); detail != "" {
		msg += "\nDetail: " + redact.Text(detail)
	}

	msg += errorCodeLine(status.Code, status.DocsURL)

	return withDeploySide(withFailureFields(withDeployLogs(errors.New(msg), logsURL), status.Code, status.Hint, status.DocsURL, logsURL), status)
}

// stallLines tells what the stall of a failed deploy was, when it was on
// the same side as the failure; empty otherwise
func stallLines(progress *api.DeployProgress, side string) (lines string) {
	if progress == nil || progress.Stall == nil || progress.Stall.Side != side {
		return
	}

	if message := panelText(progress.Stall.Message); message != "" {
		lines += "\n" + message
	}

	if readings := panelText(progress.Stall.Readings); readings != "" {
		lines += "\nReadings: " + readings
	}

	return
}

// runningCheckLine tells what is running after a failed deploy, once
// Kool.dev Cloud checked it, or that it will check once the cluster answers
// again; empty when there is nothing to tell
func runningCheckLine(status *api.DeployStatusResponse, logsURL string) string {
	check := status.RunningCheck

	if check != nil && check.Status != "pending" {
		if message := panelText(check.Message); message != "" {
			return "\n" + message
		}
		return ""
	}

	if check == nil && strings.TrimSpace(status.Side) != "cluster" {
		return ""
	}

	line := "\nKool will check what is running once the cluster answers; the deploy page will show it"
	if logsURL = strings.TrimSpace(logsURL); logsURL != "" {
		return line + ": " + logsURL
	}

	return line + "."
}

// withDeploySide adds whose side a failure is on (side) and whether the
// deploy got stuck (stalled) to the --output json error object; stalled is
// only known from a panel that reports progress
func withDeploySide(fielded shell.FieldsError, status *api.DeployStatusResponse) error {
	fielded.Fields["side"] = strings.TrimSpace(status.Side)

	if status.Progress != nil {
		fielded.Flags = map[string]bool{"stalled": status.Progress.Stall != nil}
	}

	return fielded
}

// withFailureFields adds the failure's code, hint, docs page and logs URL as
// their own fields of the --output json error object; empty ones are left out
func withFailureFields(err error, code, hint, docsURL, logsURL string) shell.FieldsError {
	return shell.FieldsError{Err: err, Fields: map[string]string{
		"code":     strings.TrimSpace(code),
		"hint":     redact.Text(strings.TrimSpace(hint)),
		"docs_url": strings.TrimSpace(docsURL),
		"logs_url": strings.TrimSpace(logsURL),
	}}
}

// errorCodeLine names the failure's code and the page on how to fix it, for
// a panel that classifies failures; empty otherwise
func errorCodeLine(code, docsURL string) string {
	if code = strings.TrimSpace(code); code == "" {
		return ""
	}

	if docsURL = strings.TrimSpace(docsURL); docsURL != "" {
		return fmt.Sprintf("\nError code: %s (how to fix it: %s)", code, docsURL)
	}

	return "\nError code: " + code
}

// buildFailedError explains a build that failed on this machine: the failing
// step, service and exit code, and the code Kool.dev Cloud classified it
// under. An interrupted build (Ctrl-C, SIGTERM) is a cancelled deploy, not a
// failure: nothing was deployed, and the exit code tells the signal (130 or
// 143) as a shell does.
func buildFailedError(err error, reported *api.DeployErrorResponse, logsURL string) error {
	if err == nil {
		// never expected, but a failure must not end up looking like a success
		err = errors.New("unknown error")
	}

	var code, docsURL string
	if reported != nil {
		code, docsURL = reported.Code, reported.DocsURL
	}

	var stepErr *cloud.BuildStepError
	if errors.As(err, &stepErr) && stepErr.Cancelled {
		return shell.ErrExitable{
			Err:  withFailureFields(fmt.Errorf("deploy cancelled: %w; nothing was deployed", err), code, "", docsURL, logsURL),
			Code: stepErr.CancelExitCode(),
		}
	}

	msg := "building images failed: " + redact.Text(err.Error()) + errorCodeLine(code, docsURL)

	return withFailureFields(withDeployLogs(errors.New(msg), logsURL), code, "", docsURL, logsURL)
}

// apiErrorWithFields gives an error the API classified (deploy/create
// answering a cluster it cannot reach) its code, hint and docs page as their
// own fields of the --output json error object
func apiErrorWithFields(err error) error {
	var apiErr *api.ErrAPI
	if errors.As(err, &apiErr) && apiErr.Code != "" {
		return withFailureFields(err, apiErr.Code, apiErr.Hint, apiErr.DocsURL, "")
	}

	return err
}

// withDeployLogs appends where to find the deploy logs to the given error
func withDeployLogs(err error, logsURL string) error {
	if logsURL == "" {
		return err
	}

	return fmt.Errorf("%w\nLogs available at: %s", err, logsURL)
}

func (d *KoolDeploy) createReleaseFile() (filename string, err error) {
	var (
		tarball *tgz.TarGz
	)

	tarball, err = tgz.NewTemp()

	if err != nil {
		return
	}

	var allFiles []string

	// new behavior - tarball only the required files
	var possibleKoolDeployYmlFiles = []string{
		"kool.cloud.yml",
		"kool.cloud.yaml",
		"kool.deploy.yml",
		"kool.deploy.yaml",
	}

	for _, file := range possibleKoolDeployYmlFiles {
		if !strings.HasPrefix(file, "/") {
			file = filepath.Join(d.env.Get("PWD"), file)
		}

		if _, err = os.Stat(file); err == nil {
			allFiles = append(allFiles, file)
			break
		}
	}

	if len(allFiles) == 0 {
		err = fmt.Errorf("no kool.cloud.yml config files found")
		return
	}

	if cf := d.env.Get("COMPOSE_FILE"); cf != "" {
		allFiles = append(allFiles, strings.Split(cf, ":")...)
	} else {
		allFiles = append(allFiles, filepath.Join(d.env.Get("PWD"), "docker-compose.yml"))
	}

	// we need to include the .env files as well
	allFiles = append(allFiles, d.cloudConfig.GetEnvFiles()...)

	progress(d.shell, "Compressing files:")
	for _, file := range allFiles {
		progress(d.shell, "  -", file)
	}

	tarball.SourceDir(d.env.Get("PWD"))

	filename, err = tarball.CompressFiles(allFiles)

	if err == nil {
		progress(d.shell, "Files compression done.")
	}

	return
}

func (d *KoolDeploy) loadAndValidateConfig() (err error) {
	if d.cloudConfig, err = cloud.ParseCloudConfig(d.env.Get("PWD"), setup.KoolDeployFile); err != nil {
		return
	}

	// the docker-compose files the deploy sends, which Kool.dev Cloud
	// merges kool.cloud.yml over (see createReleaseFile)
	if cf := d.env.Get("COMPOSE_FILE"); cf != "" {
		d.cloudConfig.ComposeFiles = strings.Split(cf, ":")
	}

	d.cloudConfig.UsesBuild = d.flags.UseBuild != ""

	if err = cloud.ValidateConfig(d.cloudConfig); err != nil {
		return
	}

	// share the www-redirection flag via environment variable
	if d.flags.WwwRedirect {
		d.env.Set("KOOL_DEPLOY_WWW_REDIRECT", "true")
	}

	// share the domain extras via environment variable
	if len(d.flags.DeployDomainExtras) > 0 {
		d.env.Set("KOOL_DEPLOY_DOMAIN_EXTRAS", strings.Join(d.flags.DeployDomainExtras, ","))
	}

	// TODO: make a call to the cloud API to validate the config
	// - validate the token is valid
	// - validate the domain is valid / the token gives access to it
	// - validate the domain extras are valid / the token gives access to them

	return
}

// printDeployWarnings prints the kool.cloud.yml warnings of a deploy just
// created: Kool.dev Cloud's, or the CLI's own when it is a version that does
// not validate the config yet, which sends no warnings at all (an empty list
// means it validated and found nothing)
func (d *KoolDeploy) printDeployWarnings(deployCreated *api.DeployCreateResponse) {
	if deployCreated.Warnings == nil {
		d.printLocalWarnings()
		return
	}

	d.printConfigWarnings(deployCreated.Warnings)
}

// printConfigWarnings prints what Kool.dev Cloud found in kool.cloud.yml
// that deploys, but most likely not as meant. Some may be errors it only
// warns about for now (WouldFail): then the deploy goes on, but will most
// likely fail, and the header says so.
func (d *KoolDeploy) printConfigWarnings(warnings []api.ConfigIssue) {
	if len(warnings) == 0 {
		return
	}

	outcome := "the deploy goes on"
	for _, warning := range warnings {
		if warning.WouldFail {
			outcome = "the deploy goes on, but will most likely fail"
			break
		}
	}

	d.Shell().Warning(fmt.Sprintf("%s %d warning(s); %s:\n%s", d.warningsSubject(warnings), len(warnings), outcome, api.RenderConfigIssues(warnings, "!")))
}

// warningsSubject names who has the warnings: the one file they are all
// in, or the files they span ("kool.cloud.yml and kool.cloud.prod.yml
// have"); each warning names its own file and line anyway
func (d *KoolDeploy) warningsSubject(warnings []api.ConfigIssue) string {
	var files []string
	seen := map[string]bool{}

	for _, warning := range warnings {
		if warning.File != "" && !seen[warning.File] {
			seen[warning.File] = true
			files = append(files, warning.File)
		}
	}

	switch {
	case len(files) == 1:
		return files[0] + " has"
	case len(files) > 1:
		return strings.Join(files[:len(files)-1], ", ") + " and " + files[len(files)-1] + " have"
	}

	if d.cloudConfig != nil && d.cloudConfig.Meta.Filename != "" {
		return d.cloudConfig.Meta.Filename + " has"
	}

	return "kool.cloud.yml has"
}

// listsConfigIssues tells whether a deploy/create error comes from a panel
// that validates kool.cloud.yml, listing its findings (even none); the API
// error may come wrapped with more about it
func listsConfigIssues(err error) bool {
	var apiErr *api.ErrAPI

	return errors.As(err, &apiErr) && apiErr.Issues != nil
}

// printLocalWarnings prints what the CLI found reading kool.cloud.yml
// itself, for a panel that does not validate it yet: one that does reports
// the same findings, with the environment's variables at hand
func (d *KoolDeploy) printLocalWarnings() {
	if d.cloudConfig == nil {
		return
	}

	for _, warning := range d.cloudConfig.Warnings {
		d.Shell().Warning("Warning: ", warning)
	}
}

func (d *KoolDeploy) cleanupReleaseFile(filename string) {
	if err := os.Remove(filename); err != nil {
		d.Shell().Error(fmt.Errorf("error trying to remove temporary tarball: %v", err))
	}
}
