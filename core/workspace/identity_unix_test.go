//go:build !windows

package workspace

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestSocketAndCreationIdentity(t *testing.T) {
	src := project(t)
	t.Chdir(src)
	socket, err := net.Listen("unix", "fsmonitor")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = socket.Close() }()
	dir, err := noHooks.Create(src, "one", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(filepath.Join(dir, "fsmonitor")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	// Replace the creation marker while keeping exactly the same inode.
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registerIdentity(dir, info); err != nil {
		t.Fatal(err)
	}
	if noHooks.Remove(src, "one", true, nil) == nil {
		t.Fatal("removed another creation")
	}
}
