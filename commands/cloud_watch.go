package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// WatchAPI is what the kool cloud watch commands call
type WatchAPI interface {
	Sites(ctx context.Context, environment string) (*api.WatchSites, json.RawMessage, error)
	Enable(ctx context.Context, request api.WatchEnableRequest) (*api.WatchSiteAnswer, json.RawMessage, error)
	Update(ctx context.Context, id int64, request api.WatchUpdateRequest) (*api.WatchSiteAnswer, json.RawMessage, error)
	Pause(ctx context.Context, id int64) (*api.WatchSiteAnswer, json.RawMessage, error)
	Resume(ctx context.Context, id int64) (*api.WatchSiteAnswer, json.RawMessage, error)
	Incidents(ctx context.Context, filter api.WatchIncidentsQuery) (*api.WatchIncidents, json.RawMessage, error)
	Incident(ctx context.Context, id int64) (*api.WatchIncidentAnswer, json.RawMessage, error)
	Ack(ctx context.Context, id int64) (*api.WatchIncidentAnswer, json.RawMessage, error)
}

// KoolCloudWatchFlags holds the flags of the kool cloud watch commands
type KoolCloudWatchFlags struct {
	// the checks of a site: enable and config
	Path        string
	Expect      []int
	Contains    string
	NotContains string
	SlowMS      int
	AlertDelay  int
	DNS         []string
	Name        string

	// status
	All bool

	// incidents
	Open  bool
	Site  string
	Limit int

	// changed are the flags given on the command line
	changed map[string]bool
}

// KoolCloudWatch runs one kool cloud watch command: action
type KoolCloudWatch struct {
	DefaultKoolService
	Flags *KoolCloudWatchFlags

	env    environment.EnvStorage
	api    WatchAPI
	table  shell.TableWriter
	action func(*KoolCloudWatch, []string) error
}

// NewKoolCloudWatch creates a kool cloud watch command service running
// action, with its default dependencies
func NewKoolCloudWatch(action func(*KoolCloudWatch, []string) error) *KoolCloudWatch {
	return &KoolCloudWatch{
		*newDefaultKoolService(),
		&KoolCloudWatchFlags{},
		environment.NewEnvStorage(),
		api.NewWatch(),
		shell.NewTableWriter(),
		action,
	}
}

// Execute runs the command's action
func (w *KoolCloudWatch) Execute(args []string) error {
	return w.action(w, args)
}

// watchRun runs w, after noting which flags the command line gave
func watchRun(w *KoolCloudWatch) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		w.Flags.changed = map[string]bool{}
		cmd.Flags().Visit(func(f *pflag.Flag) { w.Flags.changed[f.Name] = true })
		return DefaultCommandRunFunction(w)(cmd, args)
	}
}

// NewCloudWatchCommand initializes the kool cloud watch command and its
// subcommands
func NewCloudWatchCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "watch COMMAND",
		Short: "Watch your sites with Kool Watch: uptime, DNS, certificates",
		Long: `Commands for Kool Watch, which checks your sites from several locations
and alerts you when one is down, slow, its DNS changes or its certificate
is about to expire: an environment of yours, or any URL.

The commands act on the environment of --domain (or KOOL_DEPLOY_DOMAIN)
when one is set, and on your team's sites otherwise. A site is named by
its id, its name or its URL, as 'kool cloud watch status' shows it.

An environment can also be watched from its kool.cloud.yml, with a
top-level watch block that each deploy applies (see the kool.cloud.yml
reference).

The team's Watch plan covers a number of sites. When a site would go past
it, the command fails with the plan-limit error (code plan_limit) and the
link where a person on the team upgrades the plan.`,
		Example: `  kool cloud watch status
  kool cloud watch enable --domain app.example.com --path /health
  kool cloud watch enable https://www.example.com --expect 200,301
  kool cloud watch incidents --open --json`,
		Args: cobra.NoArgs,

		DisableFlagsInUseLine: true,
	}

	cmd.AddCommand(NewCloudWatchStatusCommand(NewKoolCloudWatch((*KoolCloudWatch).status)))
	cmd.AddCommand(NewCloudWatchEnableCommand(NewKoolCloudWatch((*KoolCloudWatch).enable)))
	cmd.AddCommand(NewCloudWatchDisableCommand(NewKoolCloudWatch((*KoolCloudWatch).disable)))
	cmd.AddCommand(NewCloudWatchConfigCommand(NewKoolCloudWatch((*KoolCloudWatch).config)))
	cmd.AddCommand(NewCloudWatchIncidentsCommand(NewKoolCloudWatch((*KoolCloudWatch).incidents)))
	cmd.AddCommand(NewCloudWatchIncidentCommand(NewKoolCloudWatch((*KoolCloudWatch).incident)))
	cmd.AddCommand(NewCloudWatchAckCommand(NewKoolCloudWatch((*KoolCloudWatch).ack)))
	asCommandGroup(cmd)

	return cmd
}

// isCloudWatchCommand tells whether cmd is a kool cloud watch command,
// which acts on the team's sites when no environment is set
func isCloudWatchCommand(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if c.Name() == "watch" && c.Parent() != nil && c.Parent().Name() == "cloud" {
			return true
		}
	}
	return false
}

// NewCloudWatchStatusCommand initializes kool cloud watch status
func NewCloudWatchStatusCommand(w *KoolCloudWatch) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the Watch plan and how the watched sites do",
		Long: `Shows the team's Kool Watch plan (the sites it covers, and how many are
watched), then each watched site: its status, its uptime over 30 days, its
median response time, its DNS and the days left on its certificate. A site
whose checks are paused, as when its environment is stopped, shows as
paused, with the reason below the table.

Only the environment of --domain (or KOOL_DEPLOY_DOMAIN) when one is set;
--all lists every site of the team. With --json, the answer of Kool.dev
Cloud is printed on stdout as it is: {plan, sites}.`,
		Example: `  kool cloud watch status
  kool cloud watch status --all --json`,
		Args: cobra.NoArgs,
		RunE: watchRun(w),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().BoolVar(&w.Flags.All, "all", false, "Every site of the team, even with an environment set")

	return cmd
}

// NewCloudWatchEnableCommand initializes kool cloud watch enable
func NewCloudWatchEnableCommand(w *KoolCloudWatch) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "enable [URL]",
		Short: "Start watching an environment or a URL",
		Long: `Starts watching URL, or the environment of --domain (or KOOL_DEPLOY_DOMAIN)
when no URL is given. A site already watched is resumed if it was paused,
and gets the checks the flags set. An environment's site is found whatever
path it checks; when it has several, --path must say which one.

The flags set the checks; Kool Watch's defaults apply to the rest. When the
team's Watch plan has no room for one more site, the command fails with the
plan-limit error (code plan_limit, exit code 1) and the link where a person
on the team upgrades the plan.`,
		Example: `  kool cloud watch enable --domain app.example.com
  kool cloud watch enable --domain app.example.com --path /health --contains ok
  kool cloud watch enable https://www.example.com --expect 200,301 --dns A,MX`,
		Args: cobra.MaximumNArgs(1),
		RunE: watchRun(w),

		DisableFlagsInUseLine: true,
	}

	addWatchCheckFlags(cmd, w.Flags)

	return cmd
}

// NewCloudWatchDisableCommand initializes kool cloud watch disable
func NewCloudWatchDisableCommand(w *KoolCloudWatch) *cobra.Command {
	return &cobra.Command{
		Use:   "disable [SITE]",
		Short: "Pause watching a site",
		Long: `Pauses SITE (its id, name or URL), or the environment of --domain (or
KOOL_DEPLOY_DOMAIN) when none is given: it is not checked, nor counted in
the plan, until 'kool cloud watch enable' resumes it. Its history is kept.

An environment watched from the watch block of its kool.cloud.yml stays
paused too: its next deploys save the block's checks, but do not resume it.`,
		Example: `  kool cloud watch disable --domain app.example.com
  kool cloud watch disable 12`,
		Args: cobra.MaximumNArgs(1),
		RunE: watchRun(w),

		DisableFlagsInUseLine: true,
	}
}

// NewCloudWatchConfigCommand initializes kool cloud watch config
func NewCloudWatchConfigCommand(w *KoolCloudWatch) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config SITE",
		Short: "Change the checks of a watched site",
		Long: `Changes the checks of SITE (its id, name or URL): only what the flags set.
An empty --contains or --not-contains removes that check.

An environment watched from the watch block of its kool.cloud.yml gets the
block's checks again on its next deploy: change them there instead.`,
		Example: `  kool cloud watch config 12 --path /health --slow-ms 1500
  kool cloud watch config app.example.com --contains ""`,
		Args: cobra.ExactArgs(1),
		RunE: watchRun(w),

		DisableFlagsInUseLine: true,
	}

	addWatchCheckFlags(cmd, w.Flags)
	cmd.Flags().StringVar(&w.Flags.Name, "name", "", "The name the site is shown with")

	return cmd
}

// NewCloudWatchIncidentsCommand initializes kool cloud watch incidents
func NewCloudWatchIncidentsCommand(w *KoolCloudWatch) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "incidents",
		Short: "List the incidents of the watched sites",
		Long: `Lists the latest incidents of the team's watched sites (a site down, slow,
its DNS changed, its certificate expiring or invalid), newest first; --open
only the ones still going on. Only the site of --site, else the site of the
environment of --domain (or KOOL_DEPLOY_DOMAIN) when one is set; --all lists
every site's.

With --json, the answer of Kool.dev Cloud is printed on stdout as it is:
{incidents}.`,
		Example: `  kool cloud watch incidents --open
  kool cloud watch incidents --domain app.example.com
  kool cloud watch incidents --site 12 --json`,
		Args: cobra.NoArgs,
		RunE: watchRun(w),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().BoolVar(&w.Flags.Open, "open", false, "Only the incidents still going on")
	cmd.Flags().StringVar(&w.Flags.Site, "site", "", "Only the incidents of this site (its id, name or URL)")
	cmd.Flags().BoolVar(&w.Flags.All, "all", false, "Every site's incidents, even with an environment set")
	cmd.Flags().IntVar(&w.Flags.Limit, "limit", 20, "How many incidents to list")

	return cmd
}

// NewCloudWatchIncidentCommand initializes kool cloud watch incident
func NewCloudWatchIncidentCommand(w *KoolCloudWatch) *cobra.Command {
	return &cobra.Command{
		Use:   "incident ID",
		Short: "Show one incident",
		Long: `Shows the incident ID, as 'kool cloud watch incidents' lists it: what
happened to which site, when it started, was confirmed, alerted, resolved
and acknowledged, whether a deploy was running, and what each location saw.`,
		Example: `  kool cloud watch incident 481
  kool cloud watch incident 481 --json`,
		Args: cobra.ExactArgs(1),
		RunE: watchRun(w),

		DisableFlagsInUseLine: true,
	}
}

// NewCloudWatchAckCommand initializes kool cloud watch ack
func NewCloudWatchAckCommand(w *KoolCloudWatch) *cobra.Command {
	return &cobra.Command{
		Use:   "ack ID",
		Short: "Acknowledge an incident",
		Long: `Acknowledges the incident ID: someone is on it. It stays open until the
site recovers.`,
		Example: `  kool cloud watch ack 481`,
		Args:    cobra.ExactArgs(1),
		RunE:    watchRun(w),

		DisableFlagsInUseLine: true,
	}
}

func addWatchCheckFlags(cmd *cobra.Command, flags *KoolCloudWatchFlags) {
	cmd.Flags().StringVar(&flags.Path, "path", "", "The path to check, such as /health (default /)")
	cmd.Flags().IntSliceVar(&flags.Expect, "expect", nil, "The HTTP status codes that mean up, such as 200 or 200,301 (default: any 2xx or 3xx)")
	cmd.Flags().StringVar(&flags.Contains, "contains", "", "Text the response must contain")
	cmd.Flags().StringVar(&flags.NotContains, "not-contains", "", "Text the response must not contain")
	cmd.Flags().IntVar(&flags.SlowMS, "slow-ms", 0, "A response slower than this many milliseconds is slow (100 to 30000)")
	cmd.Flags().IntVar(&flags.AlertDelay, "alert-delay", 0, "Minutes a site stays down before an alert (0 to 60)")
	cmd.Flags().StringSliceVar(&flags.DNS, "dns", nil, "DNS record types to follow for changes: "+strings.Join(cloud.WatchDNSRecordTypes, ", "))
}

var watchPathFlagPattern = regexp.MustCompile(`^/[^\s#]*$`)

// settings are the checks the flags set, as Kool Watch takes them; an
// empty --contains or --not-contains removes that check
func (w *KoolCloudWatch) settings() (settings map[string]any, err error) {
	settings = map[string]any{}
	changed := w.Flags.changed

	if changed["path"] {
		if !watchPathFlagPattern.MatchString(w.Flags.Path) {
			return nil, fmt.Errorf("--path must start with / and have no spaces nor #; got %q", w.Flags.Path)
		}
		settings["path"] = w.Flags.Path
	}

	if changed["expect"] {
		if len(w.Flags.Expect) == 0 {
			return nil, errors.New("--expect takes HTTP status codes, such as 200 or 200,301")
		}
		for _, code := range w.Flags.Expect {
			if code < 100 || code > 599 {
				return nil, fmt.Errorf("--expect takes HTTP status codes from 100 to 599; got %d", code)
			}
		}
		settings["expected_codes"] = w.Flags.Expect
	}

	for flag, key := range map[string]string{"contains": "contains", "not-contains": "not_contains"} {
		if !changed[flag] {
			continue
		}
		value := w.Flags.Contains
		if flag == "not-contains" {
			value = w.Flags.NotContains
		}
		if value == "" {
			settings[key] = nil
		} else {
			settings[key] = value
		}
	}

	if changed["slow-ms"] {
		if w.Flags.SlowMS < 100 || w.Flags.SlowMS > 30000 {
			return nil, fmt.Errorf("--slow-ms takes 100 to 30000 milliseconds; got %d", w.Flags.SlowMS)
		}
		settings["slow_ms"] = w.Flags.SlowMS
	}

	if changed["alert-delay"] {
		if w.Flags.AlertDelay < 0 || w.Flags.AlertDelay > 60 {
			return nil, fmt.Errorf("--alert-delay takes 0 to 60 minutes; got %d", w.Flags.AlertDelay)
		}
		settings["alert_delay_minutes"] = w.Flags.AlertDelay
	}

	if changed["dns"] {
		types := []string{}
		seen := map[string]bool{}
		for _, recordType := range w.Flags.DNS {
			recordType = strings.ToUpper(strings.TrimSpace(recordType))
			if !contains(cloud.WatchDNSRecordTypes, recordType) {
				return nil, fmt.Errorf("--dns takes DNS record types (%s); got %q", strings.Join(cloud.WatchDNSRecordTypes, ", "), recordType)
			}
			if !seen[recordType] {
				seen[recordType] = true
				types = append(types, recordType)
			}
		}
		if len(types) == 0 {
			return nil, fmt.Errorf("--dns takes DNS record types (%s)", strings.Join(cloud.WatchDNSRecordTypes, ", "))
		}
		settings["dns_record_types"] = types
	}

	return settings, nil
}

// domain is the environment the command acts on, when one is set
func (w *KoolCloudWatch) domain() string {
	return strings.TrimSpace(w.env.Get("KOOL_DEPLOY_DOMAIN"))
}

// status prints the plan, then the watched sites
func (w *KoolCloudWatch) status(args []string) (err error) {
	domain := w.domain()
	if w.Flags.All {
		domain = ""
	}

	wait := startWait(w.Shell(), "Reading Kool Watch")
	answer, raw, err := w.api.Sites(context.Background(), domain)
	wait.Stop()
	if err != nil {
		return explainWatchError(err)
	}

	if w.Shell().IsJSONOutput() {
		return printJSONResult(w.Shell(), raw)
	}

	if line := planLine(answer.Plan); line != "" {
		w.Shell().Println(line)
	}

	if len(answer.Sites) == 0 {
		if domain != "" {
			w.Shell().Println(fmt.Sprintf("%s is not watched. Watch it with: %s", domain, w.Shell().Copyable("kool cloud watch enable --domain "+domain)))
			return
		}
		w.Shell().Println("No sites watched yet. Watch an environment with " + w.Shell().Copyable("kool cloud watch enable --domain DOMAIN") + ", or any URL with " + w.Shell().Copyable("kool cloud watch enable URL") + ".")
		return
	}

	style := ui.StyleFor(w.Shell().OutStream())
	w.table.SetWriter(w.Shell().OutStream())
	w.table.AppendHeader("Site", "Status", "Uptime 30d", "Median", "DNS", "Cert", "ID")
	for _, site := range answer.Sites {
		w.table.AppendRow(site.Name, siteStatus(site, style), uptime(site.Uptime30d), milliseconds(site.MedianMS), dash(site.DNSState), certDays(site.CertDaysLeft), site.ID)
	}
	w.table.Render()

	for i := range answer.Sites {
		if reason := checksPaused(&answer.Sites[i]); reason != "" {
			w.Shell().Println(siteLabel(&answer.Sites[i]) + ": " + reason)
		}
	}

	return
}

// planLine tells the team's Watch plan and how much of it is used
func planLine(plan *api.WatchPlan) string {
	if plan == nil || plan.Name == "" {
		return ""
	}
	return fmt.Sprintf("Kool Watch plan: %s, %d of %d sites watched", plan.Name, plan.Used, plan.Limit)
}

// siteStatus is how a site does: paused, or what its last check found
func siteStatus(site api.WatchSite, style ui.Style) string {
	if site.Status == "paused" || checksPaused(&site) != "" {
		return "paused"
	}

	status := dash(site.LastStatus)
	switch status {
	case "up":
		return style.Green(status)
	case "down":
		return style.Red(status)
	case "partial", "slow":
		return style.Yellow(status)
	}
	return status
}

// checksPaused says, on one line, why an active site is not checked now, as
// Kool Watch puts it; empty when it is checked, or paused itself
func checksPaused(site *api.WatchSite) string {
	if site == nil || site.ChecksPaused == nil || site.Status == "paused" {
		return ""
	}
	if reason := strings.TrimSpace(printable(strings.Join(strings.Fields(site.ChecksPaused.Message), " "))); reason != "" {
		return reason
	}
	return "Checks are paused."
}

func uptime(value *float64) string {
	if value == nil {
		return "-"
	}
	return strconv.FormatFloat(*value, 'f', 2, 64) + "%"
}

func milliseconds(value *int) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprintf("%d ms", *value)
}

func certDays(value *int) string {
	if value == nil {
		return "-"
	}
	if *value == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", *value)
}

// enable starts watching a URL or the environment, or resumes it
func (w *KoolCloudWatch) enable(args []string) (err error) {
	settings, err := w.settings()
	if err != nil {
		return
	}

	request := api.WatchEnableRequest{}
	if len(settings) > 0 {
		request.Settings = settings
	}

	what := ""
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		request.URL = strings.TrimSpace(args[0])
		what = request.URL
	} else if domain := w.domain(); domain != "" {
		request.Environment = domain
		what = domain
	} else {
		return errors.New("pass the URL to watch, or --domain (or KOOL_DEPLOY_DOMAIN) to watch an environment")
	}

	var (
		ctx      = context.Background()
		answer   *api.WatchSiteAnswer
		raw      json.RawMessage
		existing *api.WatchSite
	)

	wait := startWait(w.Shell(), "Watching "+what)
	if request.Environment != "" && !w.Flags.changed["path"] {
		// the panel reads a missing path as "/": without this, an environment
		// watched on /health would get a second site instead of a resumed one
		existing, err = w.environmentSite(ctx, request.Environment)
	}
	if err == nil && existing == nil {
		answer, raw, err = w.api.Enable(ctx, request)
	}
	wait.Stop()

	var apiErr *api.ErrAPI
	if err != nil && errors.As(err, &apiErr) && apiErr.Status == http.StatusConflict && apiErr.Site != nil {
		existing, err = apiErr.Site, nil
	}

	alreadyWatched, resumed := existing != nil, false
	if existing != nil {
		// watched already: resume it if it was paused, and give it the
		// checks the flags set
		answer, raw = &api.WatchSiteAnswer{Site: existing}, nil

		if existing.Status == "paused" {
			if answer, raw, err = w.api.Resume(ctx, existing.ID); err != nil {
				return explainWatchError(err)
			}
			resumed = true
		}

		if len(settings) > 0 {
			var updated *api.WatchSiteAnswer
			if updated, raw, err = w.api.Update(ctx, existing.ID, api.WatchUpdateRequest{Settings: settings}); err != nil {
				return explainWatchError(err)
			}
			if updated.Plan == nil {
				updated.Plan = answer.Plan
			}
			answer = updated
		}
	}
	if err != nil {
		return explainWatchError(err)
	}

	if w.Shell().IsJSONOutput() {
		result := map[string]any{}
		if raw != nil {
			_ = json.Unmarshal(raw, &result)
		}
		if _, has := result["site"]; !has {
			result["site"] = answer.Site
		}
		result["already_watched"] = alreadyWatched
		result["resumed"] = resumed
		return printJSONResult(w.Shell(), result)
	}

	site := answer.Site
	if site == nil {
		site = &api.WatchSite{Name: what}
	}

	switch {
	case resumed:
		w.Shell().Success(fmt.Sprintf("%s Watching %s again (it was paused)", ui.DefaultSymbols().Success, siteLabel(site)))
	case alreadyWatched:
		w.Shell().Success(fmt.Sprintf("%s %s was already watched", ui.DefaultSymbols().Success, siteLabel(site)))
	default:
		w.Shell().Success(fmt.Sprintf("%s Watching %s", ui.DefaultSymbols().Success, siteLabel(site)))
	}
	if reason := checksPaused(site); reason != "" {
		progress(w.Shell(), "  "+reason)
	}
	if alreadyWatched && len(settings) > 0 {
		progress(w.Shell(), "  Its checks were updated.")
	}
	if line := planLine(answer.Plan); line != "" {
		progress(w.Shell(), "  "+line)
	}
	progress(w.Shell(), "  See how it does:", w.Shell().Copyable("kool cloud watch status"))

	return
}

// environmentSite is the site that watches the environment, whatever its
// path; nil with none. With several, only the path tells which one is meant
func (w *KoolCloudWatch) environmentSite(ctx context.Context, domain string) (*api.WatchSite, error) {
	// the panel answers only the environment's sites, and also takes its URL
	answer, _, err := w.api.Sites(ctx, domain)
	if err != nil || answer == nil || len(answer.Sites) == 0 {
		return nil, err
	}
	if len(answer.Sites) == 1 {
		return &answer.Sites[0], nil
	}

	paths := make([]string, len(answer.Sites))
	for i, site := range answer.Sites {
		if paths[i] = site.Settings.Path; paths[i] == "" {
			paths[i] = "/"
		}
	}
	return nil, fmt.Errorf("%s is watched on %d paths (%s): pass --path to say which one", domain, len(paths), strings.Join(paths, ", "))
}

// siteLabel names a site, with its URL when that says more
func siteLabel(site *api.WatchSite) string {
	name := strings.TrimSpace(site.Name)
	url := strings.TrimSpace(site.URL)
	switch {
	case name == "" && url == "":
		return fmt.Sprintf("site %d", site.ID)
	case name == "":
		return url
	case url == "" || strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://"), "/") == name:
		return name
	}
	return fmt.Sprintf("%s (%s)", name, url)
}

// disable pauses a site
func (w *KoolCloudWatch) disable(args []string) (err error) {
	ref := ""
	if len(args) > 0 {
		ref = args[0]
	}

	ctx := context.Background()
	site, err := w.resolveSite(ctx, ref)
	if err != nil {
		return
	}

	wait := startWait(w.Shell(), "Pausing "+siteLabel(site))
	answer, raw, err := w.api.Pause(ctx, site.ID)
	wait.Stop()
	if err != nil {
		return explainWatchError(err)
	}

	if w.Shell().IsJSONOutput() {
		return printJSONResult(w.Shell(), raw)
	}

	if answer.Site != nil {
		site = answer.Site
	}
	w.Shell().Success(fmt.Sprintf("%s Paused %s: it is not checked until you resume it", ui.DefaultSymbols().Success, siteLabel(site)))
	if line := planLine(answer.Plan); line != "" {
		progress(w.Shell(), "  "+line)
	}
	if site.Source == "kool.cloud.yml" {
		progress(w.Shell(), "  It stays paused on the next deploys too, even with the watch block in its kool.cloud.yml.")
	}
	progress(w.Shell(), "  Resume it with:", w.Shell().Copyable(resumeCommand(site)))

	return
}

// resumeCommand is the command that watches a paused site again
// (with its path: the panel tells an origin's sites apart by it)
func resumeCommand(site *api.WatchSite) string {
	command := "kool cloud watch enable URL"
	if domain := site.EnvironmentDomain(); domain != "" {
		// always with the path: the environment may have several sites
		path := site.Settings.Path
		if path == "" {
			path = "/"
		}
		return "kool cloud watch enable --domain " + domain + " --path " + shellQuote(path)
	} else if site.URL != "" {
		command = "kool cloud watch enable " + site.URL
	}
	if path := site.Settings.Path; path != "" && path != "/" {
		command += " --path " + shellQuote(path)
	}
	return command
}

// shellQuote quotes a value for a command to paste, when it needs it
func shellQuote(value string) string {
	if strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-") == "" {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// config changes the checks of a site
func (w *KoolCloudWatch) config(args []string) (err error) {
	settings, err := w.settings()
	if err != nil {
		return
	}

	request := api.WatchUpdateRequest{}
	if len(settings) > 0 {
		request.Settings = settings
	}
	if w.Flags.changed["name"] {
		if request.Name = strings.TrimSpace(w.Flags.Name); request.Name == "" {
			return errors.New("--name cannot be empty")
		}
	}
	if request.Settings == nil && request.Name == "" {
		return errors.New("nothing to change: pass the checks to set (--path, --expect, --contains, --not-contains, --slow-ms, --alert-delay, --dns) or --name")
	}

	ctx := context.Background()
	site, err := w.resolveSite(ctx, args[0])
	if err != nil {
		return
	}

	wait := startWait(w.Shell(), "Updating "+siteLabel(site))
	answer, raw, err := w.api.Update(ctx, site.ID, request)
	wait.Stop()
	if err != nil {
		return explainWatchError(err)
	}

	if w.Shell().IsJSONOutput() {
		return printJSONResult(w.Shell(), raw)
	}

	if answer.Site != nil {
		site = answer.Site
	}
	w.Shell().Success(fmt.Sprintf("%s Updated the checks of %s", ui.DefaultSymbols().Success, siteLabel(site)))
	if reason := checksPaused(site); reason != "" {
		progress(w.Shell(), "  "+reason)
	}
	if site.Source == "kool.cloud.yml" {
		progress(w.Shell(), "  It is watched from its kool.cloud.yml, whose watch block applies again on the next deploy: change the checks there too.")
	}

	return
}

// resolveSite finds the site ref names: its id, its name, its URL or its
// environment; with no ref, the environment's site
func (w *KoolCloudWatch) resolveSite(ctx context.Context, ref string) (*api.WatchSite, error) {
	ref = strings.TrimSpace(ref)

	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && id > 0 {
		return &api.WatchSite{ID: id}, nil
	}

	environment := ""
	if ref == "" {
		if environment = w.domain(); environment == "" {
			return nil, errors.New("name the site (its id, name or URL, as 'kool cloud watch status' shows it), or pass --domain for an environment")
		}
	}

	wait := startWait(w.Shell(), "Finding the site")
	answer, _, err := w.api.Sites(ctx, environment)
	wait.Stop()
	if err != nil {
		return nil, explainWatchError(err)
	}

	if environment != "" {
		for i, site := range answer.Sites {
			if strings.EqualFold(site.EnvironmentDomain(), environment) {
				return &answer.Sites[i], nil
			}
		}
		if len(answer.Sites) == 1 {
			return &answer.Sites[0], nil
		}
		return nil, fmt.Errorf("%s is not watched: watch it with 'kool cloud watch enable --domain %s'", environment, environment)
	}

	var matches []*api.WatchSite
	for i, site := range answer.Sites {
		if siteMatches(site, ref) {
			matches = append(matches, &answer.Sites[i])
		}
	}

	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no watched site is %q: 'kool cloud watch status --all' lists them", ref)
	case 1:
		return matches[0], nil
	}

	ids := make([]string, len(matches))
	for i, site := range matches {
		ids[i] = strconv.FormatInt(site.ID, 10)
	}
	return nil, fmt.Errorf("%q names %d sites (ids %s): pass the id instead", ref, len(matches), strings.Join(ids, ", "))
}

// siteMatches tells whether ref names the site: its name or its
// environment (a domain, in any case), or its URL, with or without the
// scheme and the trailing slash, whose path and query keep their case
func siteMatches(site api.WatchSite, ref string) bool {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return false
	}

	if strings.EqualFold(ref, strings.TrimSpace(site.Name)) || strings.EqualFold(ref, site.EnvironmentDomain()) {
		return true
	}

	given, ok := comparableURL(ref)
	if !ok {
		return false
	}
	watched, ok := comparableURL(site.URL)
	return ok && given == watched
}

// comparableURL is a URL as siteMatches compares it: no scheme, the host
// lowercased, the path and query as they are, no trailing slash
func comparableURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}

	parsed, err := neturl.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "", false
	}

	comparable := strings.ToLower(parsed.Host) + strings.TrimSuffix(parsed.EscapedPath(), "/")
	if parsed.RawQuery != "" {
		comparable += "?" + parsed.RawQuery
	}
	return comparable, true
}

// incidents lists the incidents
func (w *KoolCloudWatch) incidents(args []string) (err error) {
	ctx := context.Background()
	filter := api.WatchIncidentsQuery{State: "all", Limit: w.Flags.Limit}
	if w.Flags.Open {
		filter.State = "open"
	}
	if w.Flags.Limit < 1 || w.Flags.Limit > 100 {
		return fmt.Errorf("--limit takes 1 to 100; got %d", w.Flags.Limit)
	}

	switch {
	case w.Flags.changed["site"]:
		if strings.TrimSpace(w.Flags.Site) == "" {
			return errors.New("--site takes a site: its id, name or URL, as 'kool cloud watch status' shows it")
		}
		site, siteErr := w.resolveSite(ctx, w.Flags.Site)
		if siteErr != nil {
			return siteErr
		}
		filter.SiteID = site.ID

	case !w.Flags.All && w.domain() != "":
		// the environment's, as the other watch commands
		site, siteErr := w.resolveSite(ctx, "")
		if siteErr != nil {
			return siteErr
		}
		filter.SiteID = site.ID
	}

	wait := startWait(w.Shell(), "Listing incidents")
	answer, raw, err := w.api.Incidents(ctx, filter)
	wait.Stop()
	if err != nil {
		return explainWatchError(err)
	}

	if w.Shell().IsJSONOutput() {
		return printJSONResult(w.Shell(), raw)
	}

	if len(answer.Incidents) == 0 {
		if w.Flags.Open {
			w.Shell().Println("No open incidents.")
		} else {
			w.Shell().Println("No incidents.")
		}
		return
	}

	w.table.SetWriter(w.Shell().OutStream())
	w.table.AppendHeader("ID", "Site", "Kind", "State", "Started", "Resolved", "Acknowledged")
	for _, incident := range answer.Incidents {
		w.table.AppendRow(incident.ID, dash(incident.Site), incident.Kind, incident.State, watchTime(incident.StartedAt), watchTime(incident.ResolvedAt), watchTime(incident.AcknowledgedAt))
	}
	w.table.Render()

	return
}

// incidentID is the id an incident command takes
func incidentID(arg string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(arg), 10, 64)
	if err != nil || id < 1 {
		return 0, fmt.Errorf("pass the id of an incident, as 'kool cloud watch incidents' lists it; got %q", arg)
	}
	return id, nil
}

// incident shows one incident
func (w *KoolCloudWatch) incident(args []string) (err error) {
	id, err := incidentID(args[0])
	if err != nil {
		return
	}

	wait := startWait(w.Shell(), fmt.Sprintf("Reading incident %d", id))
	answer, raw, err := w.api.Incident(context.Background(), id)
	wait.Stop()
	if err != nil {
		return explainWatchError(err)
	}

	if w.Shell().IsJSONOutput() {
		return printJSONResult(w.Shell(), raw)
	}

	incident := answer.Incident
	if incident == nil {
		return fmt.Errorf("no incident %d in the answer of Kool.dev Cloud", id)
	}

	out := w.Shell()
	out.Println(fmt.Sprintf("Incident %d: %s on %s (%s)", incident.ID, incident.Kind, dash(incident.Site), incident.State))
	for _, line := range [][2]string{
		{"Started", watchTime(incident.StartedAt)},
		{"Confirmed", watchTime(incident.ConfirmedAt)},
		{"Alerted", watchTime(incident.AlertedAt)},
		{"Resolved", watchTime(incident.ResolvedAt)},
		{"Acknowledged", watchTime(incident.AcknowledgedAt)},
		{"During deploy", yesNo(incident.DuringDeploy)},
	} {
		out.Println(fmt.Sprintf("  %-14s %s", line[0]+":", line[1]))
	}
	if incident.Cause != nil && strings.TrimSpace(*incident.Cause) != "" {
		out.Println(fmt.Sprintf("  %-14s %s", "Cause:", strings.TrimSpace(*incident.Cause)))
	}
	if len(incident.Locations) > 0 {
		out.Println("  Locations:")
		for _, location := range incident.Locations {
			out.Println(fmt.Sprintf("    %s: %s", location.Location, dash(location.Error)))
		}
	}
	if incident.URL != "" {
		out.Println(fmt.Sprintf("  %-14s %s", "Details:", out.Copyable(incident.URL)))
	}
	if incident.State == "open" && incident.AcknowledgedAt == nil {
		out.Info("Acknowledge it with: ", out.Copyable(fmt.Sprintf("kool cloud watch ack %d", incident.ID)))
	}

	return
}

// ack acknowledges an incident
func (w *KoolCloudWatch) ack(args []string) (err error) {
	id, err := incidentID(args[0])
	if err != nil {
		return
	}

	wait := startWait(w.Shell(), fmt.Sprintf("Acknowledging incident %d", id))
	answer, raw, err := w.api.Ack(context.Background(), id)
	wait.Stop()
	if err != nil {
		return explainWatchError(err)
	}

	if w.Shell().IsJSONOutput() {
		return printJSONResult(w.Shell(), raw)
	}

	what := fmt.Sprintf("incident %d", id)
	if incident := answer.Incident; incident != nil && incident.Site != "" {
		what = fmt.Sprintf("incident %d (%s on %s)", id, incident.Kind, incident.Site)
	}
	w.Shell().Success(fmt.Sprintf("%s Acknowledged %s", ui.DefaultSymbols().Success, what))

	return
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// watchTime is a time of Kool Watch, in UTC to the minute; "-" when unset
func watchTime(value *string) string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return "-"
	}
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(*value))
	if err != nil {
		return strings.TrimSpace(*value)
	}
	return parsed.UTC().Format("2006-01-02 15:04 UTC")
}

// watchUpgradeHint says what the plan limit means for whoever runs the
// command: a person on the team upgrades the plan, at upgradeURL
func watchUpgradeHint(next *api.WatchNextPlan, upgradeURL string) string {
	hint := "Upgrading the Watch plan is for a person on your team"
	if next != nil && next.Name != "" {
		hint += fmt.Sprintf(" (%s covers %d sites for $%s a month)", next.Name, next.Sites, strconv.FormatFloat(next.PriceUSD, 'f', -1, 64))
	}
	if upgradeURL = strings.TrimSpace(upgradeURL); upgradeURL != "" {
		hint += ": " + upgradeURL
	} else {
		hint += ", in the dashboard"
	}
	return hint + ". Or pause a site you no longer need with 'kool cloud watch disable'."
}

// explainWatchError completes a Kool Watch error of the API: the plan
// limit with who upgrades and where, Watch being off for the team, or a
// Kool.dev Cloud without the Watch endpoints
func explainWatchError(err error) error {
	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) {
		return err
	}

	switch {
	case apiErr.Code == api.WatchCodePlanLimit || apiErr.Status == http.StatusPaymentRequired && apiErr.UpgradeURL != "":
		if strings.TrimSpace(apiErr.Code) == "" {
			apiErr.Code = api.WatchCodePlanLimit
		}
		if strings.TrimSpace(apiErr.Message) == "" {
			apiErr.Message = "the team's Kool Watch plan has no room for one more site"
		}
		apiErr.Hint = watchUpgradeHint(apiErr.NextPlan, apiErr.UpgradeURL)

	case apiErr.Code == api.WatchCodeUnavailable:
		if strings.TrimSpace(apiErr.Message) == "" {
			apiErr.Message = "Kool Watch isn't available for this team"
		}

	case strings.TrimSpace(apiErr.Code) == "" && isMissingRoute(err):
		apiErr.Message = "this Kool.dev Cloud version doesn't support 'kool cloud watch' yet"
	}

	return err
}
