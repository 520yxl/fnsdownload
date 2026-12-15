package app

import (
	"context"
	"github.com/520yxl/fnsdownload/internal/engine"
	"github.com/520yxl/fnsdownload/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func uninstallFixture(t *testing.T) string {
	t.Helper()
	r := filepath.Join(t.TempDir(), "vol1", "@appdata", "com.download.moxyis")
	if err := os.MkdirAll(filepath.Join(r, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	return r
}
func putUninstallFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("keep-or-remove"), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestUninstallPreservesAllRegisteredDownloadDirectories(t *testing.T) {
	r := uninstallFixture(t)
	legacy := filepath.Join(r, "data", "downloads", "movie.bin")
	custom := filepath.Join(r, "data", "selected", "custom.bin")
	external := filepath.Join(t.TempDir(), "downloads", "outside.bin")
	for _, p := range []string{legacy, custom, external, filepath.Join(r, "logs", "app.log"), filepath.Join(r, "config", "thunder-auth.secret"), filepath.Join(r, "data", "aria2", "settings.json"), filepath.Join(r, "data", "qbittorrent", "cache")} {
		putUninstallFile(t, p)
	}
	settings := []byte(`{"directory":"` + filepath.ToSlash(filepath.Dir(custom)) + `"}`)
	if err := os.WriteFile(filepath.Join(r, "data", "settings.json"), settings, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(r, "data", "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Upsert(context.Background(), engine.Task{ID: "test", Directory: filepath.Dir(external), Engine: "http"}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := CleanupUninstall(r, ""); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{legacy, custom, external} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal("download deleted", p, err)
		}
	}
	for _, p := range []string{"logs", "config", "data/tasks.db", "data/settings.json", "data/aria2", "data/qbittorrent"} {
		if _, err := os.Stat(filepath.Join(r, p)); !os.IsNotExist(err) {
			t.Fatal("app state retained", p, err)
		}
	}
}
func TestUninstallTaskDirectoryProtectedAfterDefaultChanges(t *testing.T) {
	r := uninstallFixture(t)
	dir := filepath.Join(r, "old-custom")
	file := filepath.Join(dir, "completed.bin")
	putUninstallFile(t, file)
	db, err := store.Open(filepath.Join(r, "data", "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Upsert(context.Background(), engine.Task{ID: "old", Directory: dir, Engine: "http"}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := CleanupUninstall(r, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("old task download removed", err)
	}
}
func TestUninstallRejectsCorruptionAndForeignRoots(t *testing.T) {
	r := uninstallFixture(t)
	marker := filepath.Join(r, "logs", "marker")
	putUninstallFile(t, marker)
	if err := os.WriteFile(filepath.Join(r, "data", "tasks.db"), []byte("broken database"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CleanupUninstall(r, ""); err == nil {
		t.Fatal("corrupt records accepted")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("deleted before validating records")
	}
	foreign := t.TempDir()
	putUninstallFile(t, filepath.Join(foreign, "marker"))
	if err := CleanupUninstall(foreign, ""); err == nil {
		t.Fatal("foreign root accepted")
	}
	if _, err := os.Stat(filepath.Join(foreign, "marker")); err != nil {
		t.Fatal("foreign data deleted")
	}
}
func TestUninstallDoesNotFollowDirectorySymlinks(t *testing.T) {
	r := uninstallFixture(t)
	outside := t.TempDir()
	marker := filepath.Join(outside, "marker")
	putUninstallFile(t, marker)
	if err := os.Symlink(outside, filepath.Join(r, "foreign-link")); err != nil {
		t.Skip(err)
	}
	if err := CleanupUninstall(r, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("followed external symlink", err)
	}
}

func TestUninstallCleansPrivateHomeButPreservesSelectedDownloads(t *testing.T) {
	r := uninstallFixture(t)
	home := filepath.Join(filepath.Dir(filepath.Dir(r)), "@apphome", "com.download.moxyis")
	file := filepath.Join(home, "downloads", "saved.bin")
	putUninstallFile(t, file)
	cache := filepath.Join(home, ".cache", "engine", "cache")
	putUninstallFile(t, cache)
	db, err := store.Open(filepath.Join(r, "data", "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Upsert(context.Background(), engine.Task{ID: "home-file", Directory: filepath.Dir(file), Engine: "http"}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := CleanupUninstall(r, home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("home download removed", err)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatal("home cache retained", err)
	}
}

