//go:build windows

package agents

import "os"

// hardLinks is the number of hard links to a file. Windows does not report
// it through os.FileInfo, so files there are always replaced through a
// temporary file.
func hardLinks(os.FileInfo) uint64 {
	return 1
}
