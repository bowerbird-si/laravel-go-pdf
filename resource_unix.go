//go:build unix

package pdf

import (
	"os"
	"syscall"
)

func openRegularInRoot(root *os.Root, rel string) (*os.File, os.FileInfo, error) {
	// Pass O_NONBLOCK so opening a FIFO never blocks before we reject non-regular files.
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, newError(ErrResourceDenied, "path "+rel+" is not a regular file")
	}
	return f, info, nil
}
