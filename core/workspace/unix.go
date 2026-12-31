//go:build !windows

package workspace

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

const creationKey = "user.kool.workspace"

func registerIdentity(path string, info os.FileInfo) (string, error) {
	if info.Sys().(*syscall.Stat_t).Ino == 256 && subvolumeID(path) != "" {
		return identity(path, info)
	}
	if err := unix.Lsetxattr(path, creationKey, []byte(rand.Text()), 0); err != nil {
		return "", fmt.Errorf("cannot mark workspace directory: %w", err)
	}
	return identity(path, info)
}

func identity(path string, info os.FileInfo) (string, error) {
	st := info.Sys().(*syscall.Stat_t)
	if st.Ino == 256 && info.IsDir() {
		if id := subvolumeID(path); id != "" {
			return id, nil
		}
	}
	var token [64]byte
	n, err := unix.Lgetxattr(path, creationKey, token[:])
	if err != nil || n < 16 {
		return "", fmt.Errorf("missing workspace creation marker on %s", path)
	}
	return fmt.Sprintf("%d:%s", st.Ino, token[:n]), nil
}

func linkID(path string, info os.FileInfo) (string, error) {
	if info.Sys().(*syscall.Stat_t).Nlink <= 1 {
		return "", nil
	}
	st := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), nil
}

func linkTime(path string, info os.FileInfo) error {
	t := unix.NsecToTimespec(info.ModTime().UnixNano())
	return unix.UtimesNanoAt(unix.AT_FDCWD, path, []unix.Timespec{t, t}, unix.AT_SYMLINK_NOFOLLOW)
}

func removeTree(path string) error {
	root, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if err = checkMounts(path); err != nil {
		return err
	}
	if root.Sys().(*syscall.Stat_t).Ino == 256 && destroySnapshot(path) {
		return nil
	}
	// Refuse to traverse foreign mounts, including nested Btrfs subvolumes.
	err = filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() {
			return nil
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		if st.Sys().(*syscall.Stat_t).Dev != root.Sys().(*syscall.Stat_t).Dev {
			return fmt.Errorf("refusing to cross mount %s", p)
		}
		if st.Mode().Perm()&0700 != 0700 {
			return os.Chmod(p, st.Mode().Perm()|0700)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return os.RemoveAll(path)
}
