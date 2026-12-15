//go:build linux

package app

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestUninstallRejectsActiveEngineLockBeforeRemovingFiles(t *testing.T) {
	r := uninstallFixture(t)
	marker := filepath.Join(r, "logs", "marker")
	putUninstallFile(t, marker)
	p := filepath.Join(r, "data", "qbittorrent", "instance.lock")
	putUninstallFile(t, p)
	f, err := os.OpenFile(p, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := CleanupUninstall(r, ""); err == nil {
		t.Fatal("active engine state removed")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("cleanup started before lock check")
	}
}

