package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// Resolve junctions and symlinks from the directory handle, even if a parent
// directory grants traversal but cannot be opened independently.
func playerRealPath(abs string) (string, error) {
	dir, err := os.Open(abs)
	if err != nil {
		return "", err
	}
	defer dir.Close()

	buf := make([]uint16, 260)
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(dir.Fd()), &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if n < uint32(len(buf)) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n)
	}
}
