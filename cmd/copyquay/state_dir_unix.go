//go:build unix

package main

import (
	"fmt"
	"os"
	"syscall"
)

func checkStateDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("check state directory: %w", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("state directory %q must be owned by the current user", path)
	}
	if info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("state directory %q must not be writable by group or others", path)
	}
	return nil
}
