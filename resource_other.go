//go:build !unix

package pdf

import "os"

func openRegularInRoot(root *os.Root, rel string) (*os.File, os.FileInfo, error) {
	f, err := root.Open(rel)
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
