package amule

import (
	"context"
	"encoding/json"
	"github.com/520yxl/fnsdownload/internal/engine"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFileLinks(t *testing.T) {
	for _, s := range []string{"ed2k://|server|127.0.0.1|4661|/", "ed2k://|file|../x|10|" + strings.Repeat("a", 32) + "|/", "ed2k://|file|x|0|" + strings.Repeat("a", 32) + "|/", "ed2k://|file|x|10|bad|/", "ed2k://|file|%00x|10|" + strings.Repeat("a", 32) + "|/"} {
		if _, err := ParseLink(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
	f, err := ParseLink("ed2k://|file|%E6%B5%8B%E8%AF%95.bin|1024|" + strings.Repeat("A", 32) + "|/")
	if err != nil || f.Name != "测试.bin" || f.Hash != strings.Repeat("a", 32) {
		t.Fatal(f, err)
	}
	f2, err := ParseLink(f.Link())
	if err != nil || f2 != f {
		t.Fatal("round trip", f2, err)
	}
}
func TestRemoveWithoutFilesNeverCallsDelete(t *testing.T) {
	method := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		var v map[string]string
		_ = json.NewDecoder(r.Body).Decode(&v)
		if r.Method != "PATCH" || v["action"] != "stop" {
			t.Errorf("destructive removal: %s %v", r.Method, v)
		}
		w.WriteHeader(200)
	}))
	defer server.Close()
	e := NewManaged(Config{})
	e.endpoint = server.URL
	e.process = &managedProcess{done: make(chan struct{})}
	e.tasks["id"] = engine.Task{ID: "id", Source: "ed2k://|file|x|10|" + strings.Repeat("a", 32) + "|/", Status: engine.StatusPaused}
	if err := e.Delete(context.Background(), "id", false); err != nil {
		t.Fatal(err)
	}
	if method != "PATCH" {
		t.Fatal(method)
	}
}
func TestStatusAndTokenRefresh(t *testing.T) {
	logins := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "auth/login") {
			logins++
			if r.URL.Query().Get("include_token") != "true" {
				t.Error("token not requested")
			}
			w.Write([]byte(`{"token":"test-session"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-session" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"status":"insufficient_disk","completed_bytes":1024,"speed_bytes_per_second":0}`))
	}))
	defer server.Close()
	e := NewManaged(Config{})
	e.endpoint = server.URL
	e.process = &managedProcess{done: make(chan struct{})}
	e.tasks["id"] = engine.Task{ID: "id", Source: "ed2k://|file|x|2048|" + strings.Repeat("a", 32) + "|/", Status: engine.StatusRunning, CreatedAt: time.Now()}
	v, err := e.Get(context.Background(), "id")
	if err != nil || v.Status != engine.StatusFailed || v.Error == "" || logins != 1 {
		t.Fatal(v, err, logins)
	}
}

func TestSubprocessOutputBoundedThroughIOCopy(t *testing.T) {
	var out cappedOutput
	if _, err := io.Copy(&out, strings.NewReader(strings.Repeat("x", 1<<20))); err != nil {
		t.Fatal(err)
	}
	if len(out.String()) != 8192 {
		t.Fatal("subprocess diagnostics exceeded memory bound", len(out.String()))
	}
}

