//go:build !windows

package main

import "path/filepath"

func playerRealPath(abs string) (string, error) {
	return filepath.EvalSymlinks(abs)
}
