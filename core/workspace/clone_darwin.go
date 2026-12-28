package workspace

import (
	"golang.org/x/sys/unix"
	"os"
)

func clonePath(src, dst string) bool         { return unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW) == nil }
func cloneData(_, _ *os.File, _ int64) error { return unix.ENOTSUP }
