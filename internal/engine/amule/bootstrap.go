package amule

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

// Official static libcurl assumes /etc/ssl/cert.pem, which fnOS need not have.
// Fetch public network lists with Go's system CA pool, then give the private
// daemon a short-lived loopback URL. Never change the host's certificate files
// or disable TLS verification.
func (e *Engine) Bootstrap(c context.Context) error {
	resources := map[string][]byte{}
	var failures []error
	client := &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(r *http.Request, _ []*http.Request) error {
		if r.URL.Scheme != "https" || r.URL.Hostname() != "upd.emule-security.org" {
			return errors.New("节点列表重定向目标无效")
		}
		return nil
	}}
	defer client.CloseIdleConnections()
	for _, name := range []string{"server.met", "nodes.dat"} {
		req, err := http.NewRequestWithContext(c, "GET", "https://upd.emule-security.org/"+name, nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			failures = append(failures, errors.New(name+" 下载失败，请稍后更新节点列表"))
			continue
		}
		b, readErr := io.ReadAll(io.LimitReader(res.Body, (8<<20)+1))
		res.Body.Close()
		if res.StatusCode != 200 || readErr != nil || len(b) == 0 || len(b) > 8<<20 {
			failures = append(failures, errors.New(name+" 返回的节点列表无效"))
			continue
		}
		resources[name] = b
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("ED2K 引擎已关闭")
	}
	e.bootstrapError = ""
	defer func() {
		if len(failures) > 0 {
			e.bootstrapError = errors.Join(failures...).Error()
		}
	}()
	if len(resources) == 0 {
		return errors.Join(failures...)
	}
	if err := e.ready(c); err != nil {
		failures = append(failures, err)
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	key := make([]byte, 24)
	if _, err = rand.Read(key); err != nil {
		listener.Close()
		return err
	}
	prefix := "/" + hex.EncodeToString(key) + "/"
	mux := http.NewServeMux()
	for name, data := range resources {
		b := data
		mux.HandleFunc("GET "+prefix+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(b)
		})
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 2 * time.Second}
	if e.bootstrapServer != nil {
		_ = e.bootstrapServer.Close()
	}
	e.bootstrapServer = server
	go func() { _ = server.Serve(listener) }()
	go func() { timer := time.NewTimer(30 * time.Second); defer timer.Stop(); <-timer.C; _ = server.Close() }()
	base := "http://" + listener.Addr().String() + prefix
	for name := range resources {
		path := "servers_update"
		if name == "nodes.dat" {
			path = "kad/update"
		}
		if err = e.request(c, "POST", path, map[string]string{"url": base + name}, nil); err != nil {
			failures = append(failures, err)
		}
	}
	_ = e.request(c, "POST", "networks/connect", nil, nil)
	return errors.Join(failures...)
}

