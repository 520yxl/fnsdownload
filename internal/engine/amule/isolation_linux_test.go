//go:build linux && (amd64 || arm64)

package amule

import (
	"context"
	"github.com/520yxl/fnsdownload/internal/engine"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOfficialNativeIsolation(t *testing.T) {
	binary := os.Getenv("AMULE_TEST_BINARY")
	if binary == "" {
		t.Skip("official Linux runtime not supplied")
	}
	unrelated := exec.Command("sleep", "90")
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unrelated.Process.Kill(); _ = unrelated.Wait() }()
	root := t.TempDir()
	downloads := filepath.Join(root, "downloads")
	if err := os.MkdirAll(downloads, 0750); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(downloads, "unrelated.txt")
	_ = os.WriteFile(marker, []byte("keep"), 0600)
	cfg := Config{Binary: binary, StateDir: filepath.Join(root, "state"), DownloadDir: downloads}
	e := NewManaged(cfg)
	defer e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if err := e.Health(ctx); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	err := e.ready(ctx)
	e.mu.Unlock()
	if err != nil {
		if b, readErr := os.ReadFile(filepath.Join(cfg.StateDir, "logfile")); readErr == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if !strings.Contains(strings.ToLower(line), "password") && !strings.Contains(strings.ToLower(line), "token") {
					t.Log(line)
				}
			}
		}
		t.Fatal(err)
	}
	other := NewManaged(cfg)
	other.mu.Lock()
	err = other.ready(ctx)
	other.mu.Unlock()
	if err == nil {
		other.Close()
		t.Fatal("shared profile accepted")
	}
	task, err := e.Create(ctx, engine.CreateRequest{URL: "ed2k://|file|Ark-isolation-test.bin|1024|" + strings.Repeat("a", 32) + "|/", Directory: downloads})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		err = e.Pause(ctx, task.ID)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	got, err := e.Get(ctx, task.ID)
	if err != nil || got.Status != "paused" {
		t.Fatal(got, err)
	}
	if got.Directory == downloads || !strings.HasPrefix(got.Directory, downloads+string(os.PathSeparator)) {
		t.Fatal("not in isolated folder", got.Directory)
	}
	if err = e.Start(ctx, task.ID); err != nil {
		t.Fatal("resume", err)
	}
	if err = e.Pause(ctx, task.ID); err != nil {
		t.Fatal("pause after resume", err)
	}
	if err = e.Delete(ctx, task.ID, false); err != nil {
		t.Fatal(err)
	}
	recovered, err := e.Create(ctx, engine.CreateRequest{URL: task.Source, Directory: downloads})
	if err != nil || recovered.Directory != task.Directory {
		t.Fatal("preserved record recovery", recovered, err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "keep" {
		t.Fatal("unrelated download touched", err)
	}
	if err = e.Close(); err != nil {
		t.Fatal(err)
	}
	e.process = nil
	if _, err = os.Stat(filepath.Join("/proc", strconv.Itoa(unrelated.Process.Pid))); err != nil {
		t.Fatal("foreign process affected", err)
	}
}

