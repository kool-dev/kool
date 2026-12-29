package workspace

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func removeTree(path string) error       { return os.RemoveAll(path) }
func linkTime(string, os.FileInfo) error { return nil }
func clonePath(string, string) bool      { return false }

func fileID(path string, linksOnly bool) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return "", err
	}
	if linksOnly && info.NumberOfLinks < 2 {
		return "", nil
	}
	return fmt.Sprintf("%d:%d:%d", info.VolumeSerialNumber, uint64(info.FileIndexHigh)<<32|uint64(info.FileIndexLow), info.CreationTime.Nanoseconds()), nil
}
func identity(path string, _ os.FileInfo) (string, error)            { return fileID(path, false) }
func registerIdentity(path string, info os.FileInfo) (string, error) { return identity(path, info) }
func linkID(path string, _ os.FileInfo) (string, error)              { return fileID(path, true) }

// ReFS FSCTL_DUPLICATE_EXTENTS_TO_FILE. Clone whole clusters then trim padding.
func cloneData(in, out *os.File, size int64) error {
	if size == 0 {
		return nil
	}
	var err error
	for _, cluster := range []int64{4096, 65536} {
		end := (size + cluster - 1) & -cluster
		if err = out.Truncate(end); err != nil {
			return err
		}
		for pos := int64(0); pos < end; pos += 1 << 30 {
			req := struct {
				Handle                 windows.Handle
				Source, Target, Length int64
			}{windows.Handle(in.Fd()), pos, pos, min(end-pos, 1<<30)}
			var n uint32
			err = windows.DeviceIoControl(windows.Handle(out.Fd()), 0x98344, (*byte)(unsafe.Pointer(&req)), uint32(unsafe.Sizeof(req)), nil, 0, &n, nil)
			if err != nil {
				break
			}
		}
		if err == nil {
			return out.Truncate(size)
		}
		if err != windows.ERROR_INVALID_PARAMETER {
			return err
		}
	}
	return err
}
