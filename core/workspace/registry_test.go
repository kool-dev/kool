package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var noHooks Hooks

func project(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "project")
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReplacedWorkspace(t *testing.T) {
	src := project(t)
	dir, err := noHooks.Create(src, "task", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = noHooks.Remove(src, "task", true, func(string) error { return errors.New("stop failed") }); err == nil {
		t.Fatal("ignored stop failure")
	}
	err = noHooks.Remove(src, "task", true, func(path string) error {
		if e := os.Rename(path, path+".old"); e != nil {
			t.Fatal(e)
		}
		if e := os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
		return nil
	})
	if err == nil {
		t.Fatal("removed replacement")
	}
	if err = os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err = List(src, true); err != nil {
		t.Fatal(err)
	}
	if _, err = noHooks.Create(src, "task", true); err != nil {
		t.Fatal(err)
	}
}

func TestSiblingCopies(t *testing.T) {
	src := project(t)
	file := filepath.Join(src, "a")
	if err := os.WriteFile(file, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, filepath.Join(src, "b")); err != nil {
		t.Fatal(err)
	}
	first, err := noHooks.Create(src, "one", true)
	if err != nil {
		t.Fatal(err)
	}
	a, err := os.Stat(filepath.Join(first, "a"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(filepath.Join(first, "b"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(a, b) || !a.ModTime().Equal(stamp) {
		t.Fatal("lost metadata or hard link")
	}
	if err = os.WriteFile(filepath.Join(first, "b"), []byte("updated"), 0644); err != nil {
		t.Fatal(err)
	}
	second, err := noHooks.Create(first, "two", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = noHooks.Remove(src, "one", true, nil); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{file: "original", filepath.Join(second, "a"): "updated"} {
		data, e := os.ReadFile(path)
		if e != nil || string(data) != want {
			t.Fatalf("%s: %q, %v", path, data, e)
		}
	}
}

func TestConcurrentCreates(t *testing.T) {
	src := project(t)
	done := make(chan error, 2)
	for _, name := range []string{"a", "b"} {
		go func() { _, err := noHooks.Create(src, name, true); done <- err }()
	}
	for range 2 {
		if e := <-done; e != nil {
			t.Error(e)
		}
	}
	paths, e := List(src, false)
	if e != nil || len(paths) != 2 {
		t.Fatal(paths, e)
	}
}
