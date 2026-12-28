package commands

import (
	"context"
	"errors"
	"fmt"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	"os"
	"strings"
	"time"
)

// WatchConfigSyncer applies the watch block of an environment's
// kool.cloud.yml (nil config: the file has none)
type WatchConfigSyncer interface {
	SyncEnvironmentConfig(ctx context.Context, domain string, config map[string]any) (*api.WatchConfigSync, error)
}

// The longest a deploy waits on Kool Watch, once it is live: with a watch
// block to apply, and with none, when it only tells there is none
const (
	watchSyncTimeout        = 20 * time.Second
	watchSyncNoBlockTimeout = 5 * time.Second
)

// errWatchSyncInterrupted is a signal ending the wait on Kool Watch
var errWatchSyncInterrupted = errors.New("interrupted")

// Outcomes of the watch block of a deploy, in its --json result
const (
	watchSyncWatching    = "watching"
	watchSyncPaused      = "paused"
	watchSyncPlanLimit   = "plan_limit"
	watchSyncUnavailable = "unavailable"
	watchSyncUnsupported = "unsupported"
	watchSyncFailed      = "error"
)

// watchSyncResult is what became of the watch block of kool.cloud.yml, in
// the --json result of a deploy
type watchSyncResult struct {
	Status     string `json:"status"`
	SiteID     int64  `json:"site_id,omitempty"`
	URL        string `json:"url,omitempty"`
	Message    string `json:"message,omitempty"`
	UpgradeURL string `json:"upgrade_url,omitempty"`
	// ChecksPaused is why the site, though watched, is not checked now
	ChecksPaused *api.WatchChecksPaused `json:"checks_paused,omitempty"`
}

// syncWatch applies the watch block of kool.cloud.yml to the environment
// just deployed, or tells Kool Watch the file has none (it then pauses the
// site the file had enabled, and only that one). It never fails the
// deploy, which is live already: a problem is one line, and only when the
// file has a block, so a deploy with none says nothing about Kool Watch.
// The result is nil when the file has no block. A signal on interrupted ends
// the wait at once, as one more problem: the deploy succeeded, so it still
// prints its result and exits with 0 (128+signal is for a deploy whose
// outcome is not known yet).
func (d *KoolDeploy) syncWatch(interrupted <-chan os.Signal) (result *watchSyncResult) {
	if d.watchSync == nil || d.cloudConfig == nil {
		return nil
	}

	domain := strings.TrimSpace(d.env.Get("KOOL_DEPLOY_DOMAIN"))
	if domain == "" {
		return nil
	}

	var config map[string]any
	declared, timeout := d.cloudConfig.Watch != nil, watchSyncNoBlockTimeout
	if declared {
		timeout = watchSyncTimeout
		config = d.cloudConfig.Watch.Payload()
	}

	waiting, interrupt := context.WithCancelCause(context.Background())
	defer interrupt(nil)
	ctx, cancel := context.WithTimeout(waiting, timeout)
	defer cancel()

	go func() {
		select {
		case <-interrupted:
			interrupt(errWatchSyncInterrupted)
		case <-ctx.Done():
		}
	}()

	answer, err := d.watchSync.SyncEnvironmentConfig(ctx, domain, config)
	if err != nil && errors.Is(context.Cause(ctx), errWatchSyncInterrupted) {
		err = errWatchSyncInterrupted
	}

	var apiErr *api.ErrAPI
	switch {
	case err == nil && answer != nil && answer.Warning != nil:
		d.watchNote(answer.Note)
		return d.watchPlanLimit(declared, domain, answer.Warning.Message, answer.Warning.NextPlan, answer.Warning.UpgradeURL)

	case err == nil:
		note := ""
		if answer != nil {
			note = d.watchNote(answer.Note)
		}
		if !declared {
			return nil
		}

		result = &watchSyncResult{Status: watchSyncWatching, Message: note}
		if answer != nil && answer.Site != nil {
			result.SiteID, result.URL = answer.Site.ID, answer.Site.URL
			result.ChecksPaused = answer.Site.ChecksPaused
			if answer.Site.Status == "paused" {
				result.Status = watchSyncPaused
			}
		}
		if note != "" {
			// the note says what became of the site
			return result
		}

		what := domain
		if result.URL != "" {
			what = result.URL
		}
		if result.Status == watchSyncPaused {
			progress(d.Shell(), "  Kool Watch:", what+" is paused (see", d.Shell().Copyable("kool cloud watch status")+")")
			return result
		}
		if answer != nil {
			if reason := checksPaused(answer.Site); reason != "" {
				progress(d.Shell(), "  Kool Watch:", what+":", reason, "(see", d.Shell().Copyable("kool cloud watch status")+")")
				return result
			}
		}
		progress(d.Shell(), "  Kool Watch:", "watching "+what+" (see", d.Shell().Copyable("kool cloud watch status")+")")
		return result

	case errors.As(err, &apiErr) && (apiErr.Code == api.WatchCodePlanLimit || apiErr.Status == http.StatusPaymentRequired):
		return d.watchPlanLimit(declared, domain, apiErr.Message, apiErr.NextPlan, apiErr.UpgradeURL)

	case !declared:
		// no block, and Kool Watch could not hear it: nothing the file
		// asked for is lost
		return nil

	case errors.As(err, &apiErr) && apiErr.Code == api.WatchCodeUnavailable:
		d.Shell().Info("Kool Watch isn't available for this team: the watch block of kool.cloud.yml was not applied.")
		return &watchSyncResult{Status: watchSyncUnavailable, Message: "Kool Watch isn't available for this team"}

	case errors.As(err, &apiErr) && strings.TrimSpace(apiErr.Code) == "" && isMissingRoute(err):
		d.Shell().Info("This Kool.dev Cloud doesn't support Kool Watch yet: the watch block of kool.cloud.yml was not applied.")
		return &watchSyncResult{Status: watchSyncUnsupported, Message: "this Kool.dev Cloud doesn't support Kool Watch yet"}
	}

	message := watchErrorMessage(err)
	d.Shell().Warning(fmt.Sprintf("Kool Watch: the watch block of kool.cloud.yml was not applied (%s). The deploy is done; the next one tries again.", message))
	return &watchSyncResult{Status: watchSyncFailed, Message: message}
}

// watchNote prints the note Kool Watch sent with the sync (a site a person
// paused, which the file does not resume), as one line; it returns the
// note, empty when there is none
func (d *KoolDeploy) watchNote(note string) string {
	if note = strings.Join(strings.Fields(note), " "); note != "" {
		d.Shell().Info("Kool Watch: " + note)
	}
	return note
}

// watchPlanLimit tells that the team's Watch plan has no room for the
// environment, and where a person upgrades it
func (d *KoolDeploy) watchPlanLimit(declared bool, domain, message string, next *api.WatchNextPlan, upgradeURL string) *watchSyncResult {
	if !declared {
		// never expected: a file with no block asks for no site
		return nil
	}

	message = strings.TrimSpace(message)
	if message == "" {
		message = "the team's Kool Watch plan has no room for one more site"
	}

	d.Shell().Warning(fmt.Sprintf("Kool Watch: %s %s is not watched. %s", strings.TrimSuffix(message, ".")+".", domain, watchUpgradeHint(next, upgradeURL)))

	return &watchSyncResult{Status: watchSyncPlanLimit, Message: message, UpgradeURL: strings.TrimSpace(upgradeURL)}
}

// watchErrorMessage is an error of the sync in one line
func watchErrorMessage(err error) string {
	var apiErr *api.ErrAPI
	if errors.As(err, &apiErr) {
		return strings.Join(strings.Fields(apiErr.PlainMessage()), " ")
	}
	return strings.Join(strings.Fields(err.Error()), " ")
}
