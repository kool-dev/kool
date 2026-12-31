package workspace

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// st_dev cannot distinguish bind mounts on the same filesystem. Check the
// whole mount namespace before chmod, snapshot destruction or traversal.
func checkMounts(path string) error {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	return checkMountInfo(path, string(raw))
}

func checkMountInfo(path, raw string) error {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for line := range strings.Lines(raw) {
		fields := strings.SplitN(line, " ", 6)
		if len(fields) < 6 {
			return fmt.Errorf("invalid mountinfo")
		}
		mount := unescape.Replace(fields[4])
		if mount == path || strings.HasPrefix(mount, path+"/") {
			return fmt.Errorf("refusing to cross mount %s", mount)
		}
	}
	return nil
}

func clonePath(_, _ string) bool { return false }
func cloneData(in, out *os.File, _ int64) error {
	return unix.IoctlFileClone(int(out.Fd()), int(in.Fd()))
}

// Linux btrfs.h: GET_SUBVOL_INFO returns the subvolume UUID at byte 296.
func volume(fd int, request uintptr, args *[4096]byte) bool {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), request, uintptr(unsafe.Pointer(args)))
	return errno == 0
}

func openDir(path string) (int, error) {
	return unix.Open(path, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
}

func subvolumeID(path string) string {
	fd, err := openDir(path)
	if err != nil {
		return ""
	}
	defer func() { _ = unix.Close(fd) }()
	var info [4096]byte
	if !volume(fd, 0x81f8943c, &info) {
		return ""
	}
	return "btrfs:" + hex.EncodeToString(info[296:312])
}

func snapshot(src, dst string) bool {
	st, err := os.Lstat(src)
	if err != nil || st.Sys().(*syscall.Stat_t).Ino != 256 {
		return false
	}
	fd, err := openDir(src)
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(fd) }()
	// GET_SUBVOL_ROOTREF: any nested root would become an empty stub.
	var refs [4096]byte
	if !volume(fd, 0xd000943d, &refs) || refs[4088] != 0 {
		return false
	}
	return changeSnapshot(dst, 0x50009401, fd)
}

func destroySnapshot(dst string) bool { return changeSnapshot(dst, 0x5000940f, 0) }

func changeSnapshot(dst string, op uintptr, source int) bool {
	parent, err := openDir(filepath.Dir(dst))
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(parent) }()
	var args [4096]byte
	binary.NativeEndian.PutUint64(args[:8], uint64(source))
	copy(args[8:], filepath.Base(dst))
	return volume(parent, op, &args)
}
