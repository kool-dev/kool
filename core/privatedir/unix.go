//go:build !windows

package privatedir

import (
	"os"
	"syscall"
)

func Create(path string) error { return os.Mkdir(path, 0700) }
func owned(_ string, st os.FileInfo) bool {
	return st.Mode().Perm() == 0700 && int(st.Sys().(*syscall.Stat_t).Uid) == os.Geteuid()
}
