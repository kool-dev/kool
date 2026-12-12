//go:build !windows

package agents

import (
	"os"
	"syscall"
)

// hardLinks is the number of hard links to a file
func hardLinks(info os.FileInfo) uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(stat.Nlink)
	}
	return 1
}
