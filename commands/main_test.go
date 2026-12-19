package commands

import (
	"kool-dev/kool/services/cloud"
	"os"
	"testing"
)

// TestMain keeps the package's tests off the local Docker: what a build can
// do is read from it, so by default the plainest builder is reported. Tests
// that need otherwise stub it (stubBuilder).
func TestMain(m *testing.M) {
	detectBuilder = func() cloud.BuilderInfo { return cloud.BuilderInfo{} }

	// the tests check output without a terminal is plain, whatever the
	// developer's shell asks for; a test that wants color sets it
	_ = os.Unsetenv("CLICOLOR_FORCE")

	os.Exit(m.Run())
}
