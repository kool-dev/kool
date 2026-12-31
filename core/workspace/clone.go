package workspace

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func cloneTree(ctx context.Context, src, dst string, allowCopy bool, links map[string]string) error {
	parent, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !parent.IsDir() {
		return fmt.Errorf("expected directory: %s", src)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return err
		}
		from, to := filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())
		info, e := entry.Info()
		if e != nil {
			return e
		}
		switch {
		case info.IsDir():
			if err = os.Mkdir(to, 0700); err == nil {
				err = cloneTree(ctx, from, to, allowCopy, links)
			}
		case info.Mode().IsRegular():
			key, e := linkID(from, info)
			if e != nil {
				return e
			}
			if first := links[key]; first != "" {
				err = os.Link(first, to)
			} else {
				err = cloneFile(from, to, info, allowCopy)
				if key != "" {
					links[key] = to
				}
			}
		case info.Mode()&os.ModeSymlink != 0:
			target, e := os.Readlink(from)
			if e != nil {
				return e
			}
			err = os.Symlink(target, to)
			if err == nil {
				err = linkTime(to, info)
			}
		case info.Mode()&os.ModeSocket != 0:
			// Runtime endpoints (e.g. Git fsmonitor) belong to the source process.
			continue
		default:
			return fmt.Errorf("unsupported special file %s", from)
		}
		if err != nil {
			return err
		}
	}
	return metadata(dst, parent)
}

func metadata(dst string, st os.FileInfo) error {
	if err := os.Chtimes(dst, st.ModTime(), st.ModTime()); err != nil {
		return err
	}
	return os.Chmod(dst, st.Mode().Perm())
}

func cloneFile(src, dst string, info os.FileInfo, allowCopy bool) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	actual, err := in.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, actual) {
		return fmt.Errorf("file changed during clone: %s", src)
	}
	if clonePath(src, dst) {
		return nil
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	err = cloneData(in, out, actual.Size())
	if err != nil {
		if !allowCopy {
			_ = out.Close()
			return fmt.Errorf("cannot clone %s (use --copy to allow a full copy): %w", src, err)
		}
		if err = out.Truncate(0); err == nil {
			if _, err = out.Seek(0, 0); err == nil {
				_, err = io.Copy(out, in)
			}
		}
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return metadata(dst, info)
}
