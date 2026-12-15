package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/520yxl/fnsdownload/internal/engine"
	amuleengine "github.com/520yxl/fnsdownload/internal/engine/amule"
	aria2engine "github.com/520yxl/fnsdownload/internal/engine/aria2"
	httpengine "github.com/520yxl/fnsdownload/internal/engine/http"
	qbengine "github.com/520yxl/fnsdownload/internal/engine/qbittorrent"
	xunleiengine "github.com/520yxl/fnsdownload/internal/engine/xunlei"
	"github.com/520yxl/fnsdownload/internal/store"
)

type Handler struct {
	moving        map[string]bool
	amuleEngine   *amuleengine.Engine
	progressWatch map[string]progressWatch
	spaceProbe    func(string) (volumeSpace, error)
	spaceWait     map[string]string
	spacePaused   map[string]string
	retryStates   map[string]retryState
	retryBlocked  map[string]bool
	queueFailures map[string]string
	queueMu       sync.Mutex
	queue         map[string]engine.Engine
	queueCancel   context.CancelFunc
	queueDone     chan struct{}
	settingsMu    sync.Mutex
	cfg           Config
	mux           *http.ServeMux
	handler       http.Handler
	engines       *engine.Manager
	store         *store.Store
	httpEngine    *httpengine.Engine
	xunleiEngine  *xunleiengine.Engine
	aria2Engine   *aria2engine.Engine
	qbEngine      *qbengine.Engine
}

func NewHandler(cfg Config) (*Handler, error) {
	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.DownloadDir, 0750); err != nil {
		return nil, err
	}
	db, err := store.Open(cfg.DatabasePath)
	if err != nil {
		return nil, err
	}
	manager := engine.NewManager()
	httpAdapter := httpengine.New()
	if err := manager.Register(httpAdapter); err != nil {
		_ = db.Close()
		return nil, err
	}
	var aria2Adapter *aria2engine.Engine
	if cfg.Aria2Binary != "" {
		aria2Adapter = aria2engine.NewManaged(aria2engine.Config{Binary: cfg.Aria2Binary, StateDir: cfg.Aria2StateDir})
		if err := manager.Register(aria2Adapter); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	var amuleAdapter *amuleengine.Engine
	if cfg.AmuleBinary != "" {
		amuleAdapter = amuleengine.NewManaged(amuleengine.Config{Binary: cfg.AmuleBinary, StateDir: cfg.AmuleStateDir, DownloadDir: cfg.DownloadDir})
		if err := manager.Register(amuleAdapter); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	var qbAdapter *qbengine.Engine
	if cfg.QBittorrentBinary != "" {
		qbAdapter = qbengine.NewManaged(qbengine.Config{Binary: cfg.QBittorrentBinary, StateDir: cfg.QBittorrentStateDir})
		if err := manager.Register(qbAdapter); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	var xunleiAdapter *xunleiengine.Engine
	if !cfg.DisableXunlei {
		xunleiAdapter = xunleiengine.New(cfg.Xunlei)
		if err := manager.Register(xunleiAdapter); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	h := &Handler{cfg: cfg, mux: http.NewServeMux(), engines: manager, store: db, httpEngine: httpAdapter, xunleiEngine: xunleiAdapter, aria2Engine: aria2Adapter, qbEngine: qbAdapter, amuleEngine: amuleAdapter}
	if err := h.restoreTasks(); err != nil {
		_ = manager.Close()
		_ = db.Close()
		return nil, err
	}
	h.startQueue()
	h.routes()
	prefix := strings.TrimRight(cfg.GatewayPrefix, "/")
	if prefix == "" {
		h.handler = h.mux
	} else {
		h.handler = http.StripPrefix(prefix, h.mux)
	}
	return h, nil
}

func (h *Handler) restoreTasks() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tasks, err := h.store.List(ctx)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if task.RelocatedFile {
			continue
		}
		if h.retryBlocked == nil {
			h.retryBlocked = make(map[string]bool)
		}
		h.retryBlocked[task.ID] = true
		task.RetryAt = nil
		if task.Engine == "amule" && h.amuleEngine != nil {
			native := task
			native.ID = nativeTaskID(task)
			native.NativeID = ""
			restored := bindTask(h.amuleEngine.RestoreTask(native), task)
			if err := h.store.Upsert(ctx, restored); err != nil {
				return err
			}
		}
		if task.Engine == "qbittorrent" && h.qbEngine != nil {
			native := task
			native.ID = nativeTaskID(task)
			native.NativeID = ""
			restored := bindTask(h.qbEngine.RestoreTask(native), task)
			if err := h.store.Upsert(ctx, restored); err != nil {
				return err
			}
		}
		if task.Engine == "aria2" && h.aria2Engine != nil {
			native := task
			native.ID = nativeTaskID(task)
			native.NativeID = ""
			restored := bindTask(h.aria2Engine.RestoreTask(native), task)
			if err := h.store.Upsert(ctx, restored); err != nil {
				return err
			}
		}
		if task.Engine == "xunlei" && h.xunleiEngine != nil {
			native := task
			native.ID = nativeTaskID(task)
			native.NativeID = ""
			restored := bindTask(h.xunleiEngine.RestoreTask(native), task)
			if err := h.store.Upsert(ctx, restored); err != nil {
				return err
			}
		}
		if task.Engine == "http" {
			native := task
			native.ID = nativeTaskID(task)
			native.NativeID = ""
			restored := bindTask(h.httpEngine.RestoreTask(native), task)
			if err := h.store.Upsert(ctx, restored); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.handler.ServeHTTP(w, r) }
func (h *Handler) Close() error {
	if h.queueCancel != nil {
		h.queueCancel()
		<-h.queueDone
	}
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var first error
	stored, listErr := h.store.List(ctx)
	if listErr != nil {
		first = listErr
	}
	for _, saved := range stored {
		e, ok := h.engineFor(saved)
		if !ok {
			continue
		}
		task, err := e.Get(ctx, saved.ID)
		if err != nil {
			continue
		}
		if task.Status == engine.StatusRunning || task.Status == engine.StatusQueued {
			if err := e.Pause(ctx, task.ID); err != nil && first == nil {
				first = err
			}
			task.Status = engine.StatusPaused
			task.SpeedBytes = 0
		}
		if err := h.store.Upsert(ctx, task); err != nil && first == nil {
			first = err
		}
	}

	if err := h.engines.Close(); err != nil && first == nil {
		first = err
	}
	if err := h.store.Close(); err != nil && first == nil {
		first = err
	}
	return first
}

func (h *Handler) routes() {
	h.settingsRoutes()
	h.moveRoutes()
	h.aria2Routes()
	h.amuleRoutes()
	h.qbRoutes()
	h.xunleiRoutes()
	h.mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "service": "fnsdownload", "version": "1.0.3", "runtime": "go", "database": "sqlite"})
	})
	h.mux.HandleFunc("GET /api/system", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"download_dir": filepath.Clean(h.cfg.DownloadDir), "data_dir": filepath.Clean(h.cfg.DataDir), "database": "sqlite"})
	})
	h.mux.HandleFunc("GET /api/engines", func(w http.ResponseWriter, r *http.Request) {
		type info struct {
			Name  string `json:"name"`
			Ready bool   `json:"ready"`
			Error string `json:"error,omitempty"`
		}
		out := make([]info, 0)
		for _, name := range h.engines.Names() {
			e, _ := h.engines.Get(name)
			err := e.Health(r.Context())
			item := info{Name: name, Ready: err == nil}
			if err != nil {
				item.Error = err.Error()
			}
			out = append(out, item)
		}
		writeJSON(w, 200, out)
	})
	h.mux.HandleFunc("GET /api/tasks", h.listTasks)
	h.mux.HandleFunc("POST /api/tasks", h.createTask)
	h.mux.HandleFunc("POST /api/tasks/{id}/{action}", h.taskAction)
	if info, err := os.Stat(filepath.Join(h.cfg.UIPath, "index.html")); err == nil && !info.IsDir() {
		h.mux.Handle("/", http.FileServer(http.Dir(h.cfg.UIPath)))
	} else {
		h.mux.Handle("/", webHandler())
	}
}

func (h *Handler) listTasks(w http.ResponseWriter, r *http.Request) {
	if !requireGatewayUser(w, r) {
		return
	}
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	out := make(map[string]engine.Task)
	savedTasks, err := h.store.List(r.Context())
	if err != nil {
		writeError(w, 500, "无法读取任务记录")
		return
	}
	bindings := make(map[string]engine.Task, len(savedTasks))
	for _, saved := range savedTasks {
		bindings[saved.Engine+"/"+nativeTaskID(saved)] = saved
	}
	for _, name := range h.engines.Names() {
		e, _ := h.engines.Get(name)
		items, err := e.List(r.Context())
		if err != nil {
			continue
		}
		for _, task := range items {
			saved, known := bindings[name+"/"+task.ID]
			if !known || saved.RelocatedFile {
				continue
			}
			task = bindTask(task, saved)
			if _, waiting := h.queue[task.ID]; waiting {
				task.Status = engine.StatusQueued
				task.Error = ""
				task.SpeedBytes = 0
			}
			if reason, failed := h.queueFailures[task.ID]; failed {
				task.Status = engine.StatusFailed
				task.Error = reason
				task.SpeedBytes = 0
			}
			task = h.storageMetadata(h.retryMetadata(task))
			if saved, err := h.store.Save(r.Context(), task); err == nil {
				task = saved
			}
			out[task.ID] = task
		}
	}
	stored, err := h.store.List(r.Context())
	if err == nil {
		for _, task := range stored {
			if _, ok := out[task.ID]; !ok {
				out[task.ID] = h.storageMetadata(h.retryMetadata(task))
			}
		}
	}
	result := make([]engine.Task, 0, len(out))
	for _, task := range out {
		result = append(result, task)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].CreatedAt.Equal(result[j].CreatedAt) {
			return result[i].ID < result[j].ID
		}
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	writeJSON(w, 200, result)
}

func (h *Handler) createTask(w http.ResponseWriter, r *http.Request) {
	if !requireGatewayUser(w, r) {
		return
	}
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	var input struct {
		Torrent         []byte            `json:"torrent,omitempty"`
		TorrentPath     string            `json:"torrent_path,omitempty"`
		AllowDuplicate  bool              `json:"allow_duplicate"`
		FallbackEnabled *bool             `json:"fallback_enabled"`
		Engine          string            `json:"engine"`
		URL             string            `json:"url"`
		Directory       string            `json:"directory"`
		Name            string            `json:"name"`
		Headers         map[string]string `json:"headers"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeError(w, 400, "invalid JSON body")
		return
	}
	if input.TorrentPath != "" {
		if len(input.Torrent) > 0 || strings.TrimSpace(input.URL) != "" {
			writeError(w, 400, "请分别提交链接、本地种子或 NAS 种子文件")
			return
		}
		data, err := readNASTorrent(r.Context(), r.Header.Get("X-Trim-Userid"), input.TorrentPath)
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		input.Torrent = data
	}
	if len(input.Torrent) > 8<<20 {
		writeError(w, 400, "种子文件最大 8 MB")
		return
	}
	if len(input.Torrent) > 0 {
		source, err := qbengine.TorrentMagnet(input.Torrent)
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		input.URL = source
	}
	ed2k := strings.HasPrefix(strings.ToLower(strings.TrimSpace(input.URL)), "ed2k:")
	if ed2k {
		f, err := amuleengine.ParseLink(input.URL)
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		input.URL = f.Link()
	}
	bt := strings.HasPrefix(strings.ToLower(strings.TrimSpace(input.URL)), "magnet:")
	if bt {
		if _, err := qbengine.MagnetHash(input.URL); err != nil {
			writeError(w, 400, err.Error())
			return
		}
	}
	if !input.AllowDuplicate {
		existing, err := h.store.List(r.Context())
		if err != nil {
			writeError(w, 500, "无法检查重复任务")
			return
		}
		for _, task := range existing {
			if canonicalDownloadURL(task.Source) == canonicalDownloadURL(input.URL) {
				writeJSON(w, 409, map[string]any{"error": "此链接已有下载任务，请选择跳过或再次下载", "duplicate": true})
				return
			}
		}
	}
	if err := xunleiengine.ValidateHeaders(input.Headers); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	automatic := input.Engine == "" || input.Engine == "auto"
	if automatic {
		input.Engine = h.autoSourceEngine(r.Context(), input.URL, len(input.Headers) > 0)
		if input.Engine == "" {
			writeError(w, 503, "当前没有满足任务要求的可用下载引擎")
			return
		}
	}
	if ed2k != (input.Engine == "amule") {
		writeError(w, 400, "ED2K 文件链接请使用 aMule 引擎")
		return
	}
	if bt != (input.Engine == "qbittorrent") {
		writeError(w, 400, "磁力链接和种子请使用 qBittorrent；普通链接请使用 HTTP 下载引擎")
		return
	}
	if len(input.Headers) > 0 && input.Engine != "xunlei" {
		writeError(w, 400, "自定义请求头目前仅适用于迅雷引擎")
		return
	}
	e, ok := h.engines.Get(input.Engine)
	if !ok {
		writeError(w, 400, "unknown download engine")
		return
	}
	dir, err := h.authorizedDirectory(r, input.Directory)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	// Explicit duplicate downloads must not share partial files with existing tasks.
	if input.AllowDuplicate {
		dir, err = os.MkdirTemp(dir, "MoxYi-repeat-")
		if err != nil {
			writeError(w, 500, "无法创建独立下载目录")
			return
		}
	}
	task, err := e.Create(r.Context(), engine.CreateRequest{URL: input.URL, Directory: dir, Name: input.Name, Torrent: input.Torrent})
	if err != nil {
		if input.AllowDuplicate {
			_ = os.Remove(dir)
		}
		writeError(w, 400, err.Error())
		return
	}
	task.AutoEngine = (input.FallbackEnabled == nil || *input.FallbackEnabled) && !bt && !ed2k && len(input.Headers) == 0
	task.HeadersRequired = len(input.Headers) > 0
	task.TriedEngines = []string{task.Engine}
	task.FallbackRoot = dir
	if err = h.store.Upsert(r.Context(), task); err != nil {
		_ = e.Delete(r.Context(), task.ID, false)
		writeError(w, 500, "could not persist download task")
		return
	}
	if len(input.Headers) > 0 {
		if err = e.(*xunleiengine.Engine).SetHeaders(r.Context(), task.ID, input.Headers); err != nil {
			_ = e.Delete(r.Context(), task.ID, false)
			_ = h.store.Delete(r.Context(), task.ID)
			writeError(w, 502, err.Error())
			return
		}
	}
	if err = h.enqueue(r.Context(), e, task.ID); err != nil {
		task.Status = engine.StatusFailed
		task.Error = err.Error()
		task.UpdatedAt = time.Now().UTC()
		_ = h.store.Upsert(r.Context(), task)
		// Creation succeeded even though starting failed. Return its identity so
		// batch clients do not retry this URL and create a duplicate task.
		writeJSON(w, 502, map[string]any{"error": err.Error(), "task_id": task.ID})
		return
	}
	if updated, getErr := e.Get(r.Context(), task.ID); getErr == nil {
		task = bindTask(updated, task)
	}
	if _, waiting := h.queue[task.ID]; waiting {
		task.Status = engine.StatusQueued
		task.Error = ""
	}
	_ = h.store.Upsert(r.Context(), task)
	writeJSON(w, 202, task)
}

func (h *Handler) taskAction(w http.ResponseWriter, r *http.Request) {
	if !requireGatewayUser(w, r) {
		return
	}
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	id, action := r.PathValue("id"), r.PathValue("action")
	saved, getErr := h.store.Get(r.Context(), id)
	if getErr != nil {
		writeError(w, 404, "task not found")
		return
	}
	if h.moving[id] {
		writeError(w, 409, "文件正在移动，请稍后操作")
		return
	}
	selected, ok := h.engineFor(saved)
	if !ok {
		writeError(w, 404, "task engine not found")
		return
	}

	var err error
	switch action {
	case "cancel-retry":
		if h.retryBlocked == nil {
			h.retryBlocked = make(map[string]bool)
		}
		h.retryBlocked[id] = true
		delete(h.retryStates, id)
	case "pause":
		current, getErr := selected.Get(r.Context(), id)
		_, waiting := h.queue[id]
		if !(waiting && getErr == nil && current.Status == engine.StatusFailed) {
			err = selected.Pause(r.Context(), id)
		}
	case "retry":
		task, getErr := selected.Get(r.Context(), id)
		_, startFailed := h.queueFailures[id]
		if getErr != nil || (task.Status != engine.StatusFailed && !startFailed) {
			writeError(w, 409, "仅失败任务可以重试")
			return
		}
		err = h.enqueue(r.Context(), selected, id)
	case "resume":
		err = h.enqueue(r.Context(), selected, id)
	case "delete", "delete-files":
		err = selected.Delete(r.Context(), id, action == "delete-files")
	default:
		writeError(w, 400, "unsupported task action")
		return
	}
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	if action == "resume" || action == "retry" {
		delete(h.retryStates, id)
		delete(h.retryBlocked, id)
		delete(h.spaceWait, id)
		delete(h.spacePaused, id)
	}
	if action == "pause" || action == "delete" || action == "delete-files" {
		delete(h.progressWatch, id)
		delete(h.spaceWait, id)
		delete(h.spacePaused, id)
		if h.retryBlocked == nil {
			h.retryBlocked = make(map[string]bool)
		}
		h.retryBlocked[id] = true
		delete(h.retryStates, id)
	}
	if action != "resume" && action != "retry" && action != "cancel-retry" {
		delete(h.queue, id)
		delete(h.queueFailures, id)
	}
	if action == "delete" || action == "delete-files" {
		if err := h.store.Delete(r.Context(), id); err != nil {
			writeError(w, 500, "could not remove task record")
			return
		}
	} else if task, getErr := selected.Get(r.Context(), id); getErr == nil {
		if _, waiting := h.queue[id]; waiting {
			task.Status = engine.StatusQueued
			task.Error = ""
		}
		task = h.storageMetadata(h.retryMetadata(task))
		_ = h.store.Upsert(r.Context(), task)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) safeDownloadDir(relative string) (string, error) {
	root, err := filepath.Abs(h.cfg.DownloadDir)
	if err != nil {
		return "", err
	}
	target := root
	if relative != "" {
		if filepath.IsAbs(relative) {
			return "", errors.New("absolute download paths are not allowed")
		}
		target = filepath.Join(root, filepath.Clean(relative))
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("download path escapes the configured download directory")
	}
	if err := os.MkdirAll(target, 0750); err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	realRel, err := filepath.Rel(realRoot, realTarget)
	if err != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) {
		return "", errors.New("download directory resolves outside the configured root")
	}
	return realTarget, nil
}
func requireGatewayUser(w http.ResponseWriter, r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("X-Trim-Userid")) == "" {
		writeError(w, 401, "request must come through the fnOS authenticated gateway")
		return false
	}
	return true
}
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message})
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// Preserve query parameters and path case: signed URLs can depend on both.
func canonicalDownloadURL(raw string) string {
	if f, err := amuleengine.ParseLink(raw); err == nil {
		return "ed2k:" + f.Hash
	}
	if hash, err := qbengine.MagnetHash(raw); err == nil {
		return "magnet:" + hash
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return strings.TrimSpace(raw)
	}
	u.Fragment = ""
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if (u.Scheme == "http" && u.Port() == "80") || (u.Scheme == "https" && u.Port() == "443") {
		u.Host = u.Hostname()
		if strings.Contains(u.Host, ":") {
			u.Host = "[" + u.Host + "]"
		}
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}
