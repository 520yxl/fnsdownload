package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/520yxl/fnsdownload/internal/engine"
)

// Relocated completed files are managed by the application, independently of
// native download records whose old filesystem locations are no longer valid.
type relocatedEngine struct{ task engine.Task }

func (e *relocatedEngine) Name() string                     { return e.task.Engine }
func (e *relocatedEngine) Initialize(context.Context) error { return nil }
func (e *relocatedEngine) Health(context.Context) error     { return nil }
func (e *relocatedEngine) Create(context.Context, engine.CreateRequest) (engine.Task, error) {
	return engine.Task{}, engine.ErrUnsupported
}
func (e *relocatedEngine) Get(_ context.Context, id string) (engine.Task, error) {
	if id != e.task.ID {
		return engine.Task{}, engine.ErrNotFound
	}
	return e.task, nil
}
func (e *relocatedEngine) List(context.Context) ([]engine.Task, error) {
	return []engine.Task{e.task}, nil
}
func (e *relocatedEngine) Start(context.Context, string) error  { return engine.ErrUnsupported }
func (e *relocatedEngine) Resume(context.Context, string) error { return engine.ErrUnsupported }
func (e *relocatedEngine) Pause(context.Context, string) error  { return engine.ErrUnsupported }
func (e *relocatedEngine) Close() error                         { return nil }
func (e *relocatedEngine) Delete(c context.Context, id string, files bool) error {
	if id != e.task.ID {
		return engine.ErrNotFound
	}
	if !files {
		return nil
	}
	path, _, err := completedFile(e.task)
	if err != nil {
		return err
	}
	digest, err := fileDigest(c, path)
	if err != nil {
		return err
	}
	if digest != e.task.RelocatedSHA256 {
		return errors.New("文件内容已被修改，未删除，请在文件管理中处理")
	}
	return os.Remove(path)
}

func completedFile(t engine.Task) (string, os.FileInfo, error) {
	if t.Status != engine.StatusCompleted {
		return "", nil, errors.New("仅支持移动已完成任务")
	}
	if !filepath.IsAbs(t.Directory) || t.Name == "" || filepath.Base(t.Name) != t.Name || t.Name == "." || t.Name == ".." {
		return "", nil, errors.New("无法确认任务文件位置")
	}
	path := filepath.Join(t.Directory, t.Name)
	info, err := os.Lstat(path)
	if err != nil {
		return "", nil, errors.New("原文件不存在或不可访问")
	}
	if !info.Mode().IsRegular() {
		return "", nil, errors.New("暂不支持多文件目录或符号链接")
	}
	return path, info, nil
}
func fileDigest(c context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = copyContext(c, h, f)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func copyContext(c context.Context, w io.Writer, r io.Reader) (int64, error) {
	var total int64
	buf := make([]byte, 1<<20)
	for {
		if err := c.Err(); err != nil {
			return total, err
		}
		n, readErr := r.Read(buf)
		if n > 0 {
			written, err := w.Write(buf[:n])
			total += int64(written)
			if err != nil {
				return total, err
			}
			if written != n {
				return total, io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

func (h *Handler) moveRoutes() {
	h.mux.HandleFunc("GET /api/tasks/move-candidates", func(w http.ResponseWriter, r *http.Request) {
		if !requireGatewayUser(w, r) {
			return
		}
		h.queueMu.Lock()
		defer h.queueMu.Unlock()
		tasks, err := h.store.List(r.Context())
		if err != nil {
			writeError(w, 500, "无法读取任务")
			return
		}
		type candidate struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Directory string `json:"directory"`
			Reason    string `json:"reason"`
		}
		h.settingsMu.Lock()
		settings, settingsErr := h.readSettings()
		h.settingsMu.Unlock()
		if settingsErr != nil {
			writeError(w, 500, "无法读取默认目录")
			return
		}
		target := settings.Directory
		if target == "" {
			target = h.cfg.DownloadDir
		}
		target, _ = filepath.EvalSymlinks(target)
		out := []candidate{}
		for _, t := range tasks {
			if t.Status != engine.StatusCompleted || (target != "" && withinDirectory(target, t.Directory)) {
				continue
			}
			_, _, err := completedFile(t)
			reason := ""
			if err != nil {
				reason = err.Error()
			}
			if h.moving[t.ID] {
				reason = "文件正在移动"
			}
			out = append(out, candidate{t.ID, t.Name, t.Directory, reason})
		}
		writeJSON(w, 200, out)
	})
	h.mux.HandleFunc("POST /api/tasks/{id}/move", h.moveTask)
}
func (h *Handler) moveTask(w http.ResponseWriter, r *http.Request) {
	if !requireGatewayUser(w, r) {
		return
	}
	var input struct {
		Directory string `json:"directory"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&input) != nil {
		writeError(w, 400, "无效的移动请求")
		return
	}
	target, err := h.authorizedDirectory(r, input.Directory)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	h.queueMu.Lock()
	task, err := h.store.Get(r.Context(), id)
	if err != nil || h.moving[id] {
		h.queueMu.Unlock()
		writeError(w, 409, "任务不存在或正在移动")
		return
	}
	native, ok := h.engineFor(task)
	if !ok {
		h.queueMu.Unlock()
		writeError(w, 409, "无法确认引擎任务")
		return
	}
	task, err = native.Get(r.Context(), id)
	if err != nil || task.Status != engine.StatusCompleted {
		h.queueMu.Unlock()
		writeError(w, 409, "仅支持移动已完成任务")
		return
	}
	if h.moving == nil {
		h.moving = map[string]bool{}
	}
	h.moving[id] = true
	h.queueMu.Unlock()
	defer func() { h.queueMu.Lock(); delete(h.moving, id); h.queueMu.Unlock() }()
	// Both sides must be accessible to the current fnOS user, not merely the
	// privileged package account. No client-provided source path is accepted.
	if _, err = h.authorizedDirectory(r, task.Directory); err != nil {
		writeError(w, 403, err.Error())
		return
	}
	moved, err := h.copyCompleted(r.Context(), task, target)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, moved)
}

func (h *Handler) copyCompleted(c context.Context, t engine.Task, target string) (engine.Task, error) {
	source, info, err := completedFile(t)
	if err != nil {
		return t, err
	}
	sourceRoot, err := filepath.EvalSymlinks(t.Directory)
	if err != nil {
		return t, err
	}
	target, err = filepath.EvalSymlinks(target)
	if err != nil {
		return t, err
	}
	if withinDirectory(target, sourceRoot) {
		return t, nil
	}
	space, err := h.diskSpace(target)
	if err != nil {
		return t, errors.New("无法读取目标目录空间")
	}
	h.settingsMu.Lock()
	settings, settingsErr := h.readSettings()
	h.settingsMu.Unlock()
	if settingsErr != nil {
		return t, settingsErr
	}
	if space.Available < spaceRequired(info.Size(), int64(settings.DiskReserveMB)*(1<<20)) {
		return t, errors.New("目标存储空间不足")
	}
	// A private destination prevents collisions and never overwrites user files.
	dir, err := os.MkdirTemp(target, "Ark-moved-")
	if err != nil {
		return t, err
	}
	destination := filepath.Join(dir, t.Name)
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(destination)
			_ = os.Remove(dir)
		}
	}()
	in, err := os.Open(source)
	if err != nil {
		return t, err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return t, errors.New("原文件已变化，请重试")
	}
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return t, err
	}
	sum := sha256.New()
	count, copyErr := copyContext(c, io.MultiWriter(out, sum), in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return t, copyErr
	}
	latest, err := os.Lstat(source)
	if err != nil || !os.SameFile(info, latest) || latest.Size() != info.Size() || !latest.ModTime().Equal(info.ModTime()) || count != info.Size() {
		return t, errors.New("复制期间原文件发生变化，已保留原文件")
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	verified, err := fileDigest(c, destination)
	if err != nil || verified != digest {
		return t, errors.New("目标文件校验失败，已保留原文件")
	}
	moved := t
	moved.Directory = dir
	moved.RelocatedFile = true
	moved.RelocatedSHA256 = digest
	moved.Error = ""
	moved.UpdatedAt = time.Now().UTC()
	moved.EngineNote = "文件已移动，由应用维护已完成记录"
	h.queueMu.Lock()
	err = h.store.Upsert(c, moved)
	h.queueMu.Unlock()
	if err != nil {
		return t, err
	}
	committed = true
	// Only after a verified copy and durable task record may the original go.
	// If native cleanup fails, retain the original instead of touching a file
	// which may still be used by the SDK or a seeding process.
	if !t.RelocatedFile {
		if e, ok := h.engines.Get(t.Engine); !ok || e.Delete(c, nativeTaskID(t), false) != nil {
			moved.EngineNote += "；原引擎记录未清理，原文件保留"
			h.queueMu.Lock()
			_ = h.store.Upsert(context.Background(), moved)
			h.queueMu.Unlock()
			return moved, nil
		}
	}
	_ = in.Close()
	current, statErr := os.Lstat(source)
	if statErr != nil || !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		moved.EngineNote += "；原文件发生变化，未删除"
	} else if err = os.Remove(source); err != nil {
		moved.EngineNote += "；原文件删除失败，已保留副本"
	}
	h.queueMu.Lock()
	_ = h.store.Upsert(context.Background(), moved)
	h.queueMu.Unlock()
	return moved, nil
}

var _ engine.Engine = (*relocatedEngine)(nil)
