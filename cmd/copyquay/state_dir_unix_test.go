//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareStateDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	if err := prepareStateDir(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0700 {
		t.Fatalf("state directory mode = %04o, want 0700", info.Mode().Perm())
	}
	for _, unsafe := range []os.FileMode{0720, 0702} {
		if err := os.Chmod(path, unsafe); err != nil {
			t.Fatal(err)
		}
		if err := prepareStateDir(path); err == nil || !strings.Contains(err.Error(), "must not be writable by group or others") {
			t.Fatalf("unsafe state directory mode %04o was not rejected: %v", unsafe, err)
		}
	}
}
