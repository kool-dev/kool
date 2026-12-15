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

	os.Exit(m.Run())
}
