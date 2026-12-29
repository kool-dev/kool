// Package workspace manages independent copies in a private sibling directory.
package workspace

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gofrs/flock"
	"kool-dev/kool/core/privatedir"
)

const suffix = ".kool-workspaces"

var valid = regexp.MustCompile(`^[a-zA-Z0-9_+][a-zA-Z0-9_+.-]{0,254}$`)

func validName(name string) bool {
	return valid.MatchString(name) && filepath.IsLocal(name) && !strings.HasSuffix(name, ".")
}

func registry(source string) string {
	return filepath.Join(filepath.Dir(source), "."+filepath.Base(source)+suffix)
}

// Source distinguishes ordinary directories from missing or replaced copies.
func Source(dir string) (string, error) {
	parent, name := filepath.Dir(dir), filepath.Base(dir)
	if !strings.HasSuffix(parent, suffix) {
		return "", nil
	}
	if !validName(name) {
		return "", errors.New("invalid workspace name")
	}
	for _, d := range []string{parent, filepath.Join(parent, ".ids")} {
		if err := privatedir.Check(d); err != nil {
			return "", err
		}
	}
	source, err := os.ReadFile(filepath.Join(parent, ".source"))
	if err != nil {
		return "", err
	}
	root := filepath.FromSlash(string(source))
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || registry(root) != parent {
		return "", errors.New("invalid workspace registry")
	}
	record, err := os.ReadFile(filepath.Join(parent, ".ids", name))
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	id, err := identity(dir, info)
	if err != nil || !info.IsDir() || id == "" || id != string(record) {
		return "", fmt.Errorf("workspace identity changed: %s", dir)
	}
	return root, nil
}

type Registry struct {
	dir, source, cwd string
	lock             *flock.Flock
}

func open(cwd string, create, readOnly bool) (*Registry, error) {
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(cwd) || filepath.Dir(cwd) == cwd {
		return nil, errors.New("choose a project directory")
	}
	source, err := Source(cwd)
	if err != nil {
		return nil, err
	}
	if source == "" {
		source = cwd
	}
	r := &Registry{dir: registry(source), source: source, cwd: cwd}
	if _, err = os.Lstat(r.dir); errors.Is(err, os.ErrNotExist) && !create {
		return r, nil
	}
	if create {
		if _, err = os.Lstat(r.dir); errors.Is(err, os.ErrNotExist) {
			// Publish a complete registry so concurrent first creates never
			// observe a half-written source path or missing identity directory.
			tmp := filepath.Join(filepath.Dir(r.dir), ".kool-init-"+rand.Text())
			if e := privatedir.Create(tmp); e != nil {
				return nil, e
			}
			defer func() { _ = os.RemoveAll(tmp) }()
			if e := privatedir.Check(tmp); e != nil {
				return nil, e
			}
			if e := privatedir.Create(filepath.Join(tmp, ".ids")); e != nil {
				return nil, e
			}
			if e := os.WriteFile(filepath.Join(tmp, ".source"), []byte(filepath.ToSlash(source)), 0600); e != nil {
				return nil, e
			}
			if e := os.Rename(tmp, r.dir); e != nil {
				if _, err = os.Lstat(r.dir); err != nil {
					return nil, e
				}
			}
		}
	}
	for _, dir := range []string{r.dir, filepath.Join(r.dir, ".ids")} {
		if e := privatedir.Check(dir); e != nil {
			return nil, e
		}
	}
	raw, err := os.ReadFile(filepath.Join(r.dir, ".source"))
	if err != nil || filepath.FromSlash(string(raw)) != source {
		return nil, errors.New("unrelated workspace directory")
	}
	r.lock = flock.New(filepath.Join(r.dir, ".lock"))
	if os.Getenv("KOOL_HOOK_REGISTRY") == r.dir {
		// A hook already holds this lock. Inventory is safe to read during
		// a hook; nested mutations would deadlock or invalidate its target.
		if readOnly {
			return r, nil
		}
		return nil, errors.New("cannot lock the workspace registry recursively from a hook")
	}
	if err = r.lock.Lock(); err != nil {
		return nil, err
	}
	if source != cwd {
		if current, e := Source(cwd); e != nil || current != source {
			r.close()
			return nil, errors.New("workspace registration changed")
		}
	}
	return r, nil
}

func (r *Registry) close() {
	if r.lock != nil {
		_ = r.lock.Close()
	}
}

func List(cwd string, gc bool) ([]string, error) {
	r, err := open(cwd, false, !gc)
	if err != nil {
		return nil, err
	}
	defer r.close()
	paths := []string{}
	if r.lock == nil {
		return paths, nil
	}
	ids := filepath.Join(r.dir, ".ids")
	entries, err := os.ReadDir(ids)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !validName(name) || !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(r.dir, name)
		if gc {
			if _, e := os.Lstat(path); errors.Is(e, os.ErrNotExist) {
				if err = os.Remove(filepath.Join(ids, name)); err != nil {
					return nil, err
				}
			}
		} else if source, e := Source(path); e == nil && source == r.source {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// Hooks runs project commands while the registration is locked.
type Hooks func(event, path string) error

func (h Hooks) run(event, path string) error {
	if h == nil {
		return nil
	}
	return h(event, path)
}

func (h Hooks) Create(cwd, name string, allowCopy bool) (string, error) {
	return h.CreateContext(context.Background(), cwd, name, allowCopy)
}

func (h Hooks) CreateContext(ctx context.Context, cwd, name string, allowCopy bool) (string, error) {
	if !validName(name) {
		return "", errors.New("invalid workspace name")
	}
	if git, err := os.Lstat(filepath.Join(cwd, ".git")); err == nil && !git.IsDir() {
		return "", errors.New("create from a primary Git checkout or a Kool workspace")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	r, err := open(cwd, true, false)
	if err != nil {
		return "", err
	}
	defer r.close()
	path, record := filepath.Join(r.dir, name), filepath.Join(r.dir, ".ids", name)
	if _, err := os.Lstat(record); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("workspace already registered")
	}
	if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
		return "", fmt.Errorf("workspace destination unavailable: %s", path)
	}
	if err = h.run("precreate", path); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if !snapshot(r.cwd, path) {
		if err = os.Mkdir(path, 0700); err != nil {
			return "", err
		}
		err = cloneTree(ctx, r.cwd, path, allowCopy, map[string]string{})
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		var st os.FileInfo
		if st, err = os.Lstat(path); err == nil {
			var id string
			if id, err = registerIdentity(path, st); err == nil {
				err = os.WriteFile(record, []byte(id), 0600)
				if err == nil {
					if e := h.run("postcreate", path); e != nil {
						return path, fmt.Errorf("workspace created at %s; %w", path, e)
					}
					return path, nil
				}
				_ = os.Remove(record)
			}
		}
	}
	return "", errors.Join(err, removeTree(path))
}

func (h Hooks) Remove(cwd, name string, force bool, stop func(string) error) error {
	if !force {
		return errors.New("removal discards changes and local history; specify --force")
	}
	if !validName(name) {
		return errors.New("invalid workspace name")
	}
	r, err := open(cwd, false, false)
	if err != nil {
		return err
	}
	defer r.close()
	if r.cwd != r.source || r.lock == nil {
		return errors.New("remove registered copies from the source project")
	}
	path := filepath.Join(r.dir, name)
	verify := func() error {
		if src, e := Source(path); e != nil || src != r.source {
			return errors.New("not a registered workspace")
		}
		return nil
	}
	if err = verify(); err != nil {
		return err
	}
	if err = h.run("preremove", path); err != nil {
		return err
	}
	if err = verify(); err != nil {
		return err
	}
	if stop != nil {
		if err = stop(path); err != nil {
			return err
		}
		if err = verify(); err != nil {
			return err
		}
	}
	if err = removeTree(path); err != nil {
		return err
	}
	if err = os.Remove(filepath.Join(r.dir, ".ids", name)); err != nil {
		return err
	}
	if err = h.run("postremove", path); err != nil {
		return fmt.Errorf("workspace %s was removed; %w", name, err)
	}
	return nil
}
