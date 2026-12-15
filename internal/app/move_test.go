package app

import (
	"context"
	"encoding/json"
	"github.com/520yxl/fnsdownload/internal/engine"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompletedMovePreservesIdentityAndProtectsSameName(t *testing.T) {
	h, native, _, _, task := fallbackFixture(t)
	task.Status = engine.StatusCompleted
	task.Name = "done.bin"
	task.Error = ""
	native.tasks[task.ID] = task
	source := filepath.Join(task.Directory, task.Name)
	if err := os.WriteFile(source, []byte("verified file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Upsert(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	unrelated := filepath.Join(target, task.Name)
	os.WriteFile(unrelated, []byte("do not overwrite"), 0600)
	moved, err := h.copyCompleted(context.Background(), task, target)
	if err != nil {
		t.Fatal(err)
	}
	if moved.ID != task.ID || !moved.RelocatedFile || moved.Status != engine.StatusCompleted || moved.CreatedAt != task.CreatedAt || moved.Directory == task.Directory {
		t.Fatal(moved)
	}
	b, err := os.ReadFile(filepath.Join(moved.Directory, moved.Name))
	if err != nil || string(b) != "verified file" {
		t.Fatal(string(b), err)
	}
	b, _ = os.ReadFile(unrelated)
	if string(b) != "do not overwrite" {
		t.Fatal("overwrote existing target")
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("original file not removed", err)
	}
	stored, err := h.store.Get(context.Background(), task.ID)
	if err != nil || stored.Directory != moved.Directory || !stored.RelocatedFile {
		t.Fatal(stored, err)
	}
	selected, ok := h.engineFor(stored)
	if !ok {
		t.Fatal("relocated record unmanageable")
	}
	if err := h.restoreTasks(); err != nil {
		t.Fatal("relocated record failed restart restore", err)
	}
	// No native record is needed to list, open or remove a relocated file.
	live, err := selected.Get(context.Background(), task.ID)
	if err != nil || live.Directory != moved.Directory {
		t.Fatal(live, err)
	}
	os.WriteFile(filepath.Join(moved.Directory, moved.Name), []byte("user replaced file"), 0600)
	if err := selected.Delete(context.Background(), task.ID, true); err == nil {
		t.Fatal("deleted modified file")
	}
	if err := selected.Delete(context.Background(), task.ID, false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(moved.Directory, moved.Name), []byte("verified file"), 0600)
	if err := selected.Delete(context.Background(), task.ID, true); err != nil {
		t.Fatal("cannot delete relocated file", err)
	}
	if _, err := os.Stat(filepath.Join(moved.Directory, moved.Name)); !os.IsNotExist(err) {
		t.Fatal("new file not deleted", err)
	}
	if b, _ := os.ReadFile(unrelated); string(b) != "do not overwrite" {
		t.Fatal("unrelated file deleted")
	}

}

func TestMoveFailureKeepsOriginalAndTask(t *testing.T) {
	for _, scenario := range []string{"cancel", "database", "space"} {
		t.Run(scenario, func(t *testing.T) {
			h, native, _, _, task := fallbackFixture(t)
			task.Status = engine.StatusCompleted
			task.Name = "done.bin"
			native.tasks[task.ID] = task
			source := filepath.Join(task.Directory, task.Name)
			os.WriteFile(source, []byte("original"), 0600)
			h.store.Upsert(context.Background(), task)
			target := t.TempDir()
			ctx := context.Background()
			switch scenario {
			case "cancel":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "database":
				h.store.Close()
			case "space":
				h.spaceProbe = func(string) (volumeSpace, error) { return volumeSpace{Available: 0}, nil }
			}
			if _, err := h.copyCompleted(ctx, task, target); err == nil {
				t.Fatal("failure not reported")
			}
			if b, err := os.ReadFile(source); err != nil || string(b) != "original" {
				t.Fatal("lost original", err)
			}
			entries, _ := os.ReadDir(target)
			if len(entries) != 0 {
				t.Fatal("partial destination not cleaned", entries)
			}
			if _, ok := native.tasks[task.ID]; !ok {
				t.Fatal("native task removed before commit")
			}
		})
	}
}

func TestMoveRejectsDirectoryAndUnfinishedFile(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "torrent"), 0700)
	for _, task := range []engine.Task{{Status: engine.StatusCompleted, Directory: root, Name: "torrent"}, {Status: engine.StatusRunning, Directory: root, Name: "x"}, {Status: engine.StatusCompleted, Directory: root, Name: "../outside"}} {
		if _, _, err := completedFile(task); err == nil {
			t.Fatal("unsafe move accepted", task)
		}
	}
}

func TestDefaultDirectorySaveAndMoveAPIFlow(t *testing.T) {
	ctx := context.Background()
	h, native, _, _, task := fallbackFixture(t)
	task.Status = engine.StatusCompleted
	task.Name = "ready.bin"
	task.Error = ""
	native.tasks[task.ID] = task
	source := filepath.Join(task.Directory, task.Name)
	if err := os.WriteFile(source, []byte("API verified"), 0600); err != nil {
		t.Fatal(err)
	}
	h.store.Upsert(ctx, task)
	target := t.TempDir()
	outside := t.TempDir()
	allowSource := true
	originalClient := fnosHTTP
	t.Cleanup(func() { fnosHTTP = originalClient })
	t.Setenv("TRIM_API_TOKEN", "test-token")
	fnosHTTP = &http.Client{Transport: fnosRoundTrip(func(r *http.Request) (*http.Response, error) {
		var req struct {
			Req  string `json:"req"`
			Data struct {
				UID  int    `json:"uid"`
				Path string `json:"path"`
			} `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.Data.UID != 1000 {
			t.Fatal("wrong gateway user")
		}
		var data any
		if req.Req == "trim.file.getUserAccessibleFolders" {
			paths := []string{target}
			if allowSource {
				paths = append(paths, task.Directory)
			}
			data = map[string]any{"paths": paths}
		} else if req.Req == "trim.file.checkUserACL" {
			data = []map[string]any{{"path": req.Data.Path, "writable": true}}
		} else {
			t.Fatal("unexpected platform method", req.Req)
		}
		body, _ := json.Marshal(map[string]any{"code": 0, "data": data})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})}
	h.mux = http.NewServeMux()
	h.settingsRoutes()
	h.moveRoutes()
	request := func(method, path string, body any, authenticated bool) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		if authenticated {
			r.Header.Set("X-Trim-Userid", "1000")
		}
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", "/api/tasks/move-candidates", nil, false); w.Code == 200 {
		t.Fatal("unauthenticated access")
	}
	w := request("PATCH", "/api/settings", map[string]string{"directory": target}, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	saved, _ := h.store.Get(ctx, task.ID)
	if saved.Directory != task.Directory {
		t.Fatal("settings save moved existing task")
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatal("settings save touched file", err)
	}
	w = request("GET", "/api/tasks/move-candidates", nil, true)
	var candidates []map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &candidates) != nil || len(candidates) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	// Unselected / unauthorized paths and concurrent mutations must leave data alone.
	w = request("POST", "/api/tasks/"+task.ID+"/move", map[string]string{"directory": outside}, true)
	if w.Code == 200 {
		t.Fatal("ungranted target accepted")
	}
	allowSource = false
	w = request("POST", "/api/tasks/"+task.ID+"/move", map[string]string{"directory": target}, true)
	if w.Code != 403 {
		t.Fatal("ungranted source accepted", w.Code, w.Body.String())
	}
	allowSource = true
	h.moving = map[string]bool{task.ID: true}
	w = request("POST", "/api/tasks/"+task.ID+"/move", map[string]string{"directory": target}, true)
	if w.Code != 409 {
		t.Fatal("duplicate move accepted", w.Code)
	}
	delete(h.moving, task.ID)
	// An empty target inherits the newly saved default, just like new downloads.
	w = request("POST", "/api/tasks/"+task.ID+"/move", map[string]string{"directory": ""}, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var moved engine.Task
	if err := json.Unmarshal(w.Body.Bytes(), &moved); err != nil {
		t.Fatal(err)
	}
	if !moved.RelocatedFile || !withinDirectory(target, moved.Directory) || moved.ID != task.ID {
		t.Fatal(moved)
	}
	b, err := os.ReadFile(filepath.Join(moved.Directory, moved.Name))
	if err != nil || string(b) != "API verified" {
		t.Fatal("destination corrupted", err)
	}
	w = request("GET", "/api/tasks/move-candidates", nil, true)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal("offered task already in default root", w.Body.String())
	}
}

func TestCompletedMoveAcrossVolumes(t *testing.T) {
	root := os.Getenv("ARK_CROSS_VOLUME_TEST_ROOT")
	if root == "" {
		t.Skip("second writable test volume not supplied")
	}
	h, native, _, _, task := fallbackFixture(t)
	task.Status = engine.StatusCompleted
	task.Name = "cross-volume.bin"
	native.tasks[task.ID] = task
	content := strings.Repeat("cross-volume verified data\n", 100000)
	if err := os.WriteFile(filepath.Join(task.Directory, task.Name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	h.store.Upsert(context.Background(), task)
	target, err := os.MkdirTemp(root, "move-regression-")
	if err != nil {
		t.Fatal(err)
	}
	var destination string
	t.Cleanup(func() {
		if destination != "" {
			os.Remove(filepath.Join(destination, task.Name))
			os.Remove(destination)
		}
		os.Remove(target)
	})
	if filepath.VolumeName(task.Directory) == filepath.VolumeName(target) {
		t.Skip("target resolves to same volume")
	}
	moved, err := h.copyCompleted(context.Background(), task, target)
	if err != nil {
		t.Fatal(err)
	}
	destination = moved.Directory
	b, err := os.ReadFile(filepath.Join(destination, task.Name))
	if err != nil || string(b) != content {
		t.Fatal("cross-volume integrity check failed", err)
	}
	if _, err := os.Stat(filepath.Join(task.Directory, task.Name)); !os.IsNotExist(err) {
		t.Fatal("original not cleaned after verification", err)
	}
	t.Log("Cross-volume copy and checksum passed:", filepath.VolumeName(task.Directory), "to", filepath.VolumeName(target))
}
func TestNativeCleanupFailureRetainsOriginal(t *testing.T) {
	h, native, _, _, task := fallbackFixture(t)
	task.Status = engine.StatusCompleted
	task.Name = "retained.bin"
	source := filepath.Join(task.Directory, task.Name)
	os.WriteFile(source, []byte("keep original"), 0600)
	h.store.Upsert(context.Background(), task)
	delete(native.tasks, task.ID)
	moved, err := h.copyCompleted(context.Background(), task, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !moved.RelocatedFile || !strings.Contains(moved.EngineNote, "原文件保留") {
		t.Fatal("cleanup failure not reported", moved)
	}
	if b, err := os.ReadFile(source); err != nil || string(b) != "keep original" {
		t.Fatal("unsafe original removal", err)
	}
	if b, err := os.ReadFile(filepath.Join(moved.Directory, moved.Name)); err != nil || string(b) != "keep original" {
		t.Fatal("missing verified copy", err)
	}
}
