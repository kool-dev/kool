package commands

import (
	"errors"
	"kool-dev/kool/services/cloud"
	"os"
	"testing"
	"time"
)

// TestMain keeps the package's tests off the local Docker: what a build can
// do and the digests of named images are read from it, so by default the
// plainest builder is reported and no digest resolves. Tests that need
// otherwise stub them (stubBuilder).
func TestMain(m *testing.M) {
	detectBuilder = func() cloud.BuilderInfo { return cloud.BuilderInfo{} }
	resolveImageDigest = func(string, time.Duration) (string, error) {
		return "", errors.New("no docker in tests")
	}

	os.Exit(m.Run())
}
