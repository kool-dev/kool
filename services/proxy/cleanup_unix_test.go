//go:build !windows

package proxy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListenerCleanupRetry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("ROUTES", dir)
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(`#!/bin/sh
case "$1" in
container)
  if [ "$MODE" = unavailable ]; then exit 1; fi
  printf '[{"Config":{"Labels":{"dev.kool.routes":"%s"}}}]' "$ROUTES" ;;
ps) exit 1 ;;
rm) [ "$MODE" = retry ] ;;
*) exit 1 ;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	c := change{path: filepath.Join(dir, "table"), port: 8080}
	if err := os.WriteFile(c.path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"unavailable", "denied", "retry"} {
		t.Setenv("MODE", mode)
		err := c.apply(nil)
		data, readErr := os.ReadFile(c.path)
		if readErr != nil || (err == nil) != (mode == "retry") || (string(data) == "old") != (mode != "retry") {
			t.Fatal(mode, err, string(data), readErr)
		}
	}
}
