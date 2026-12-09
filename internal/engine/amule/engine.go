package amule

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"strings"
	"sync"
	"time"

	"github.com/520yxl/fnsdownload/internal/engine"
)

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string { return e.message }

type Config struct{ Binary, StateDir, DownloadDir string }
type Options struct {
	DownloadKB  int `json:"download_kb"`
	UploadKB    int `json:"upload_kb"`
	Connections int `json:"connections"`
}

func DefaultOptions() Options { return Options{UploadKB: 32, Connections: 200} }

type Engine struct {
	bootstrapStarted          bool
	bootstrapCancel           context.CancelFunc
	bootstrapError            string
	bootstrapServer           *http.Server
	mu                        sync.Mutex
	cfg                       Config
	tasks                     map[string]engine.Task
	client                    *http.Client
	endpoint, password, token string
	process                   *managedProcess
	options                   Options
	settingsError             error
	closed                    bool
}

func NewManaged(cfg Config) *Engine {
	e := &Engine{cfg: cfg, tasks: map[string]engine.Task{}, options: DefaultOptions(), client: &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("ED2K 内部接口不允许重定向") }}}
	if b, err := os.ReadFile(filepath.Join(cfg.StateDir, "settings.json")); err == nil {
		if json.Unmarshal(b, &e.options) != nil {
			e.settingsError = errors.New("ED2K 设置文件无效")
		}
	} else if !os.IsNotExist(err) {
		e.settingsError = err
	}
	if err := e.options.validate(); err != nil {
		e.settingsError = err
	}
	return e
}
func (*Engine) Name() string                         { return "amule" }
func (e *Engine) Initialize(c context.Context) error { return e.Health(c) }
func (e *Engine) Health(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("ED2K 引擎已关闭")
	}
	if e.settingsError != nil {
		return e.settingsError
	}
	return checkBinary(e.cfg)
}
func (e *Engine) request(c context.Context, method, path string, body, out any) error {
	if e.endpoint == "" {
		return errors.New("ED2K 独立实例尚未启动")
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if body == nil {
		b = nil
	}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(c, method, e.endpoint+"/api/v1/"+path, bytes.NewReader(b))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if e.token != "" {
			req.Header.Set("Authorization", "Bearer "+e.token)
		}
		res, err := e.client.Do(req)
		if err != nil {
			return errors.New("无法连接 ED2K 独立实例")
		}
		if res.StatusCode == 401 && path != "auth/login?include_token=true" && attempt == 0 {
			res.Body.Close()
			if err = e.login(c); err != nil {
				return err
			}
			continue
		}
		defer res.Body.Close()
		if res.StatusCode == 404 {
			return engine.ErrNotFound
		}
		if res.StatusCode/100 != 2 {
			var detail struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			_ = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&detail)
			reason := "本地引擎接口请求失败"
			switch detail.Error.Code {
			case "bad_request":
				reason = "接口参数不被当前 ED2K 引擎接受"
			case "amuled_rejected":
				reason = "aMule 拒绝执行操作，请刷新任务状态后重试"
			case "ec_unavailable":
				reason = "aMule 控制连接不可用，请重启应用后重试"
			case "forbidden":
				reason = "ED2K 内部接口授权不足"
			case "not_found":
				return engine.ErrNotFound
			}
			operation := method
			if method == "PATCH" {
				if command, ok := body.(map[string]string); ok {
					switch command["action"] {
					case "resume":
						operation = "继续任务"
					case "pause":
						operation = "暂停任务"
					case "stop":
						operation = "停止任务"
					}
				}
			}
			return &apiError{status: res.StatusCode, message: fmt.Sprintf("ED2K %s %s 失败（HTTP %d）：%s", operation, path, res.StatusCode, reason)}
		}
		if out != nil {
			return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
		}
		return nil
	}
	return errors.New("ED2K 登录失效")
}
func (e *Engine) login(c context.Context) error {
	var v struct {
		Token string `json:"token"`
	}
	if err := e.request(c, "POST", "auth/login?include_token=true", map[string]string{"password": e.password}, &v); err != nil {
		return err
	}
	if v.Token == "" {
		return errors.New("ED2K 登录未返回凭据")
	}
	e.token = v.Token
	return nil
}
func (o Options) validate() error {
	if o.DownloadKB < 0 || o.DownloadKB > 1048576 || o.UploadKB < 1 || o.UploadKB > 1048576 || o.Connections < 20 || o.Connections > 2000 {
		return errors.New("ED2K 设置超出范围，上传限速至少 1 KB/s")
	}
	return nil
}
func (e *Engine) Options() Options { e.mu.Lock(); defer e.mu.Unlock(); return e.options }
func (e *Engine) preferences(c context.Context, o Options) error {
	return e.request(c, "PATCH", "preferences", map[string]any{"connection": map[string]any{"max_download_kibibytes_per_second": o.DownloadKB, "max_upload_kibibytes_per_second": o.UploadKB, "max_connection_count": o.Connections}, "files": map[string]any{"add_new_downloads_paused": true}}, nil)
}
func (e *Engine) Configure(c context.Context, o Options) error {
	if err := o.validate(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("ED2K 引擎已关闭")
	}
	if e.process != nil {
		if err := e.preferences(c, o); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(e.cfg.StateDir, 0700); err != nil {
		return err
	}
	b, _ := json.Marshal(o)
	p := filepath.Join(e.cfg.StateDir, "settings.json")
	if err := os.WriteFile(p+".tmp", b, 0600); err != nil {
		return err
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return err
	}
	e.options = o
	e.settingsError = nil
	return nil
}
func (e *Engine) ready(c context.Context) error {
	if e.closed {
		return errors.New("ED2K 引擎已关闭")
	}
	if e.settingsError != nil {
		return e.settingsError
	}
	if e.process != nil {
		select {
		case <-e.process.done:
			return errors.New("ED2K 引擎意外退出，请重启应用")
		default:
			return nil
		}
	}
	return e.startProcess(c)
}

type category struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Path  string `json:"save_path"`
}

func (e *Engine) category(c context.Context, dir string) (int, error) {
	var v struct {
		Categories []category `json:"categories"`
	}
	if err := e.request(c, "GET", "categories?limit=256", nil, &v); err != nil {
		return 0, err
	}
	for _, x := range v.Categories {
		if filepath.Clean(x.Path) == dir {
			return x.Index, nil
		}
	}
	h := sha256.Sum256([]byte(dir))
	name := "Ark-" + hex.EncodeToString(h[:8])
	if err := e.request(c, "POST", "categories", map[string]string{"name": name, "save_path": dir}, nil); err != nil {
		return 0, err
	}
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := e.request(c, "GET", "categories?limit=256", nil, &v); err != nil {
			return 0, err
		}
		for _, x := range v.Categories {
			if x.Name == name && filepath.Clean(x.Path) == dir {
				return x.Index, nil
			}
		}
		select {
		case <-c.Done():
			return 0, c.Err()
		case <-deadline.C:
			return 0, errors.New("ED2K 保存目录确认超时")
		case <-tick.C:
		}
	}

}
func (e *Engine) Create(c context.Context, r engine.CreateRequest) (engine.Task, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := ParseLink(r.URL)
	if err != nil {
		return engine.Task{}, err
	}
	if !filepath.IsAbs(r.Directory) {
		return engine.Task{}, errors.New("下载目录必须为绝对路径")
	}
	// aMule identifies files by hash; parallel copies of the same hash cannot coexist.
	for _, t := range e.tasks {
		q, _ := ParseLink(t.Source)
		if q.Hash == f.Hash {
			return engine.Task{}, errors.New("此 ED2K 文件已有任务，请继续现有任务")
		}
	}
	if err = e.ready(c); err != nil {
		return engine.Task{}, err
	}
	// Reuse preserved native state only when it belongs to the requested root.
	var existing download
	if err := e.request(c, "GET", "downloads/"+f.Hash, nil, &existing); err == nil {
		var list struct {
			Categories []category `json:"categories"`
		}
		if err = e.request(c, "GET", "categories?limit=256", nil, &list); err != nil {
			return engine.Task{}, err
		}
		root, err := filepath.EvalSymlinks(r.Directory)
		if err != nil {
			return engine.Task{}, err
		}
		for _, cat := range list.Categories {
			if cat.Index != existing.Category {
				continue
			}
			dir, err := filepath.EvalSymlinks(cat.Path)
			if err != nil {
				return engine.Task{}, err
			}
			rel, err := filepath.Rel(root, dir)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				return engine.Task{}, errors.New("该 ED2K 文件已有保留分片，请选择原保存目录后重新添加")
			}
			now := time.Now().UTC()
			t := engine.Task{ID: "ed2k-" + f.Hash, Engine: e.Name(), Source: f.Link(), Name: f.Name, Directory: dir, TotalBytes: f.Size, CompletedBytes: existing.Completed, Status: engine.StatusPaused, CreatedAt: now, UpdatedAt: now}
			if existing.Status == "completed" {
				t.Status = engine.StatusCompleted
			}
			e.tasks[t.ID] = t
			return t, nil
		}
		return engine.Task{}, errors.New("无法确认原 ED2K 保存目录，未重新添加")
	} else if !errors.Is(err, engine.ErrNotFound) {
		return engine.Task{}, err
	}
	dir, err := filepath.EvalSymlinks(r.Directory)
	if err != nil {
		return engine.Task{}, err
	}
	dir, err = os.MkdirTemp(dir, "Ark-ED2K-")
	if err != nil {
		return engine.Task{}, err
	}
	cat, err := e.category(c, dir)
	if err != nil {
		return engine.Task{}, err
	}
	var result struct {
		Results []struct {
			OK bool `json:"ok"`
		} `json:"results"`
	}
	if err = e.request(c, "POST", "downloads", map[string]any{"links": []string{f.Link()}, "category_index": cat}, &result); err != nil {
		return engine.Task{}, err
	}
	if len(result.Results) != 1 || !result.Results[0].OK {
		return engine.Task{}, errors.New("ED2K 引擎拒绝该文件链接")
	}
	// The add acknowledgment is asynchronous and may be a no-op for a canceled
	// hash. Confirm a real native record before persisting a successful app task.
	until := time.Now().Add(4 * time.Second)
	for {
		var confirmed download
		err := e.request(c, "GET", "downloads/"+f.Hash, nil, &confirmed)
		if err == nil {
			break
		}
		if !errors.Is(err, engine.ErrNotFound) {
			return engine.Task{}, err
		}
		if time.Now().After(until) {
			return engine.Task{}, errors.New("ED2K 引擎未生成任务记录；该文件可能曾被取消，请勿重复提交")
		}
		select {
		case <-c.Done():
			return engine.Task{}, c.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	now := time.Now().UTC()
	t := engine.Task{ID: "ed2k-" + f.Hash, Engine: e.Name(), Source: f.Link(), Name: f.Name, Directory: dir, TotalBytes: f.Size, Status: engine.StatusPaused, CreatedAt: now, UpdatedAt: now}
	e.tasks[t.ID] = t
	return t, nil
}
func (e *Engine) RestoreTask(t engine.Task) engine.Task {
	e.mu.Lock()
	defer e.mu.Unlock()
	if t.Status != engine.StatusCompleted && t.Status != engine.StatusRemoved {
		t.Status = engine.StatusPaused
		t.SpeedBytes = 0
	}
	e.tasks[t.ID] = t
	return t
}
func hash(t engine.Task) string { f, _ := ParseLink(t.Source); return f.Hash }
func (e *Engine) action(c context.Context, id, action string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, ok := e.tasks[id]
	if !ok {
		return engine.ErrNotFound
	}
	if t.Status == engine.StatusCompleted {
		return engine.ErrUnsupported
	}
	if err := e.ready(c); err != nil {
		return err
	}
	if err := e.request(c, "PATCH", "downloads/"+hash(t), map[string]string{"action": action}, nil); err != nil {
		if completionRace(err) {
			if _, ok := e.completedDownload(c, hash(t)); ok {
				t.Status = engine.StatusCompleted
				t.CompletedBytes = t.TotalBytes
				t.SpeedBytes = 0
				t.Error = ""
				t.UpdatedAt = time.Now().UTC()
				e.tasks[id] = t
				return nil
			}
		}
		return err
	}
	if action == "resume" {
		t.Status = engine.StatusRunning
		if !e.bootstrapStarted {
			e.bootstrapStarted = true
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			e.bootstrapCancel = cancel
			go func() { defer cancel(); _ = e.Bootstrap(ctx) }()
		}

		_ = e.request(c, "POST", "networks/connect", nil, nil)
	} else {
		t.Status = engine.StatusPaused
		t.SpeedBytes = 0
	}
	t.UpdatedAt = time.Now().UTC()
	e.tasks[id] = t
	return nil
}
func (e *Engine) Start(c context.Context, id string) error  { return e.action(c, id, "resume") }
func (e *Engine) Resume(c context.Context, id string) error { return e.Start(c, id) }
func (e *Engine) Pause(c context.Context, id string) error  { return e.action(c, id, "pause") }

type download struct {
	Hash      string `json:"hash"`
	Category  int    `json:"category_index"`
	Status    string `json:"status"`
	Name      string `json:"name"`
	Size      int64  `json:"size_bytes"`
	Completed int64  `json:"completed_bytes"`
	Speed     int64  `json:"speed_bytes_per_second"`
	ECID      int64  `json:"ecid"`
	Directory string `json:"directory"`
}

// Completion can race an operation on the active-download resource. Confirm
// the exact hash in aMule's completed list; byte counts alone are not proof.
func (e *Engine) completedDownload(c context.Context, hash string) (download, bool) {
	ctx, cancel := context.WithTimeout(c, 2*time.Second)
	defer cancel()
	for offset := 0; offset < 10000; offset += 100 {
		var page struct {
			Downloads []download `json:"downloads"`
		}
		if err := e.request(ctx, "GET", fmt.Sprintf("downloads?status=completed&limit=100&offset=%d", offset), nil, &page); err != nil {
			return download{}, false
		}
		for _, d := range page.Downloads {
			if strings.EqualFold(d.Hash, hash) && d.Status == "completed" {
				return d, true
			}
		}
		if len(page.Downloads) < 100 {
			break
		}
	}
	return download{}, false
}
func completionRace(err error) bool {
	var detail *apiError
	return errors.Is(err, engine.ErrNotFound) || (errors.As(err, &detail) && detail.status == 400)
}

func (e *Engine) Get(c context.Context, id string) (engine.Task, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, ok := e.tasks[id]
	if !ok {
		return t, engine.ErrNotFound
	}
	if e.process == nil || t.Status == engine.StatusRemoved || t.Status == engine.StatusCompleted {
		return t, nil
	}
	var d download
	err := e.request(c, "GET", "downloads/"+hash(t), nil, &d)
	if completionRace(err) {
		if completed, ok := e.completedDownload(c, hash(t)); ok {
			d = completed
			err = nil
		}
	}
	if err != nil {
		if errors.Is(err, engine.ErrNotFound) && time.Since(t.CreatedAt) < 15*time.Second {
			return t, nil
		}
		return t, err
	}
	t.CompletedBytes = d.Completed
	t.SpeedBytes = d.Speed
	t.UpdatedAt = time.Now().UTC()
	t.Error = ""
	switch d.Status {
	case "completed":
		t.Status = engine.StatusCompleted
		t.CompletedBytes = t.TotalBytes
	case "paused", "stopped":
		t.Status = engine.StatusPaused
	case "downloading", "waiting", "hashing", "allocating", "completing":
		t.Status = engine.StatusRunning
	case "erroneous", "insufficient_disk", "unknown":
		t.Status = engine.StatusFailed
		t.Error = "ED2K 引擎状态：" + d.Status
	default:
		t.Status = engine.StatusFailed
		t.Error = "未知 ED2K 引擎状态"
	}
	e.tasks[id] = t
	return t, nil
}
func (e *Engine) List(c context.Context) ([]engine.Task, error) {
	e.mu.Lock()
	ids := make([]string, 0, len(e.tasks))
	for id := range e.tasks {
		ids = append(ids, id)
	}
	e.mu.Unlock()
	var out []engine.Task
	for _, id := range ids {
		t, err := e.Get(c, id)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}
func (e *Engine) Delete(c context.Context, id string, files bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, ok := e.tasks[id]
	if !ok {
		return engine.ErrNotFound
	}
	if err := e.ready(c); err != nil {
		return err
	}
	var err error
	if files {
		var d download
		if err = e.request(c, "GET", "downloads/"+hash(t), nil, &d); err != nil {
			return err
		}
		var body any
		if d.Status == "completed" {
			body = map[string]any{"confirmed_target": map[string]any{"ecid": d.ECID, "name": d.Name, "directory": d.Directory, "status": "completed"}}
		}
		err = e.request(c, "DELETE", "downloads/"+hash(t), body, nil)
	} else if t.Status == engine.StatusCompleted {
		err = e.request(c, "POST", "downloads_clear_completed", map[string]string{"hash": hash(t)}, nil)
	} else {
		err = e.request(c, "PATCH", "downloads/"+hash(t), map[string]string{"action": "stop"}, nil)
	}
	if err != nil {
		return err
	}
	delete(e.tasks, id)
	return nil
}
func (e *Engine) Network(c context.Context) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ready(c); err != nil {
		return nil, err
	}
	var v any
	err := e.request(c, "GET", "status", nil, &v)
	if m, ok := v.(map[string]any); ok && e.bootstrapError != "" {
		m["bootstrap_error"] = e.bootstrapError
	}
	return v, err
}

func (e *Engine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	if e.bootstrapCancel != nil {
		e.bootstrapCancel()
	}
	if e.bootstrapServer != nil {
		_ = e.bootstrapServer.Close()
		e.bootstrapServer = nil
	}
	if e.process == nil {
		return nil
	}
	c, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	for _, t := range e.tasks {
		if t.Status != engine.StatusCompleted {
			_ = e.request(c, "PATCH", "downloads/"+hash(t), map[string]string{"action": "pause"}, nil)
		}
	}
	return e.stopProcess()
}
