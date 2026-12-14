package commands

import (
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"net/url"
	"strings"
)

// Variables that send kool's requests, and with them the Kool Cloud API
// token, to another site. They are read from the environment of the shell
// that runs kool only, never from a project's .env or .env.local, which a
// cloned repository may have committed.
const (
	agentsURLEnv = "KOOL_AGENTS_URL"
	apiURLEnv    = "KOOL_API_URL"
)

// defaultAPIURL is the Kool.dev Cloud API
const defaultAPIURL = "https://kool.dev/api"

// envFromFile tells whether a variable came from a .env file; a variable so
// tests can fake it
var envFromFile = environment.FromEnvFile

// siteURLFromEnv reads a variable that points kool at another site. A value
// loaded from a .env file is ignored, with a warning when warn is set. The
// URL must be https, or http on this machine (localhost, 127.0.0.1, ::1).
func siteURLFromEnv(env environment.EnvStorage, sh shell.Shell, key string, warn bool) (value string, err error) {
	if value = strings.TrimSpace(env.Get(key)); value == "" {
		return
	}

	if envFromFile(key) {
		if warn {
			sh.Warning(fmt.Sprintf("Ignoring %s=%s from a .env file: kool reads %s only from the environment of the shell that runs it (export it there to use it).", key, value, key))
		}
		return "", nil
	}

	if err = checkSiteURL(key, value); err != nil {
		return "", err
	}

	return
}

// checkSiteURL refuses a URL kool must not send requests to: not https,
// except http on this machine
func checkSiteURL(key, value string) error {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%s=%s is not a URL", key, value)
	}

	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(u.Hostname()) {
			return nil
		}
	}

	return fmt.Errorf("%s=%s: kool only sends requests to https URLs (http only to localhost, 127.0.0.1 or ::1)", key, value)
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// applyCloudAPIURL points the Kool.dev Cloud API client at KOOL_API_URL when
// the shell's environment sets it, and says so when that is not kool.dev
// (announce). A KOOL_API_URL from a .env file is ignored: the API token
// must never be sent to a URL a repository chose.
func applyCloudAPIURL(env environment.EnvStorage, sh shell.Shell, announce bool) (err error) {
	var apiURL string
	if apiURL, err = siteURLFromEnv(env, sh, apiURLEnv, announce); err != nil || apiURL == "" {
		return
	}

	api.SetBaseURL(apiURL)

	if announce && strings.TrimRight(apiURL, "/") != defaultAPIURL {
		sh.Warning(fmt.Sprintf("Using the Kool.dev Cloud API at %s (from %s), not kool.dev.", apiURL, apiURLEnv))
	}

	return
}
