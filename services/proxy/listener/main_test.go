package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLookupAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "table")
	l := listener{path: path}
	data := `[{"Hosts":["*.demo.test"]},{"Hosts":["app.demo.test"]}]`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	first := l.lookup("app.demo.test")
	wildcard := l.lookup("other.demo.test")
	if first == nil || wildcard == nil || first == wildcard || l.lookup("App.Demo.test.:443") != first {
		t.Fatal("exact and wildcard precedence")
	}
	if l.lookup("more.other.demo.test") != nil || l.lookup("demo.test") != nil {
		t.Fatal("wildcard matched wrong label count")
	}
	if err := os.WriteFile(path+".new", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
	if l.lookup("app.demo.test") != nil {
		t.Fatal("stale route")
	}
}
