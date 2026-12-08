package app

import (
	"path/filepath"
	"testing"
)

func TestXunleiCanBeExcluded(t *testing.T) {
	root := t.TempDir()
	h, err := NewHandler(Config{DisableXunlei: true, DataDir: root, DatabasePath: filepath.Join(root, "tasks.db"), DownloadDir: filepath.Join(root, "downloads")})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, ok := h.engines.Get("xunlei"); ok {
		t.Fatal("disabled Xunlei engine registered")
	}
	if h.xunleiEngine != nil {
		t.Fatal("disabled Xunlei engine allocated")
	}
}

