package xunleiengine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsPersistWithoutLogin(t *testing.T) {
	cfg := Config{StateDir: filepath.Join(t.TempDir(), "state")}
	e := New(cfg)
	o := e.Options()
	o.Concurrent = 7
	if err := e.Configure(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if New(cfg).Options() != o {
		t.Fatal("offline settings not persisted")
	}
	if e.initialized || e.auth != nil {
		t.Fatal("saving settings initialized authorization")
	}
}
func TestCredentialStorage(t *testing.T) {
	cfg := Config{SecretFile: filepath.Join(t.TempDir(), "config", "secret")}
	e := New(cfg)
	if _, err := e.SaveProductSecret("short"); err == nil {
		t.Fatal("short credential accepted")
	}
	if restart, err := e.SaveProductSecret(strings.Repeat("x", 40)); err != nil || restart {
		t.Fatal(restart, err)
	}
	if configured, _, _ := e.CredentialStatus(); !configured {
		t.Fatal("credential not detected")
	}
	b, err := os.ReadFile(cfg.SecretFile)
	if err != nil || string(b) != strings.Repeat("x", 40) {
		t.Fatal("credential did not persist")
	}
	e.initialized = true
	if restart, err := e.SaveProductSecret(strings.Repeat("y", 40)); err != nil || !restart {
		t.Fatal("initialized engine must request restart", err)
	}
}

