package workspace

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"strings"
)

func checkMounts(path string) error {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return err
	}
	for {
		mounts := make([]unix.Statfs_t, n+16)
		n, err = unix.Getfsstat(mounts, unix.MNT_NOWAIT)
		if err != nil {
			return err
		}
		if n == len(mounts) {
			continue
		}
		for _, m := range mounts[:n] {
			mount := unix.ByteSliceToString(m.Mntonname[:])
			if mount == path || strings.HasPrefix(mount, path+"/") {
				return fmt.Errorf("refusing to cross mount %s", mount)
			}
		}
		return nil
	}
}

func clonePath(src, dst string) bool         { return unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW) == nil }
func cloneData(_, _ *os.File, _ int64) error { return unix.ENOTSUP }
