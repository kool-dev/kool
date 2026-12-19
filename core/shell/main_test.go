package shell

import (
	"os"
	"testing"
)

// TestMain keeps the tests' output plain without a terminal, whatever the
// developer's shell asks for; a test that wants color sets it
func TestMain(m *testing.M) {
	_ = os.Unsetenv("CLICOLOR_FORCE")

	os.Exit(m.Run())
}
