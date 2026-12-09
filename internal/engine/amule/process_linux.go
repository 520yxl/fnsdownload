//go:build linux && (amd64 || arm64)

package amule

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func freePort() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
func (e *Engine) startProcess(c context.Context) error {
	if err := checkBinary(e.cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(e.cfg.StateDir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(e.cfg.StateDir, "instance.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return errors.New("本应用 ED2K 实例目录正在使用中")
	}
	p := &managedProcess{lock: lock, done: make(chan struct{})}
	e.process = p
	success := false
	defer func() {
		if !success {
			_ = e.stopProcess()
			e.process = nil
			e.endpoint = ""
			e.token = ""
		}
	}()
	ports := map[int]bool{}
	values := []int{}
	for len(values) < 4 {
		port, err := freePort()
		if err != nil {
			return err
		}
		if !ports[port] {
			ports[port] = true
			values = append(values, port)
		}
	}
	ec, api, tcp, udp := values[0], values[1], values[2], values[3]
	// P2P UDP must also be free. Never reuse another application's occupied socket.
	probe, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", udp))
	if err != nil {
		return errors.New("无法分配独立 ED2K UDP 端口")
	}
	probe.Close()
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return err
	}
	e.password = hex.EncodeToString(key)
	digest := md5.Sum([]byte(e.password))
	incoming := filepath.Join(e.cfg.DownloadDir, "Ark-ED2K")
	temp := filepath.Join(incoming, ".parts")
	for _, d := range []string{incoming, temp} {
		if err = os.MkdirAll(d, 0750); err != nil {
			return err
		}
	}
	cfg := fmt.Sprintf("[eMule]\nNick=Ark Download\nAutoconnect=0\nReconnect=1\nPort=%d\nUDPPort=%d\nUPnPEnabled=0\nConnectToKad=0\nConnectToED2K=0\nAddNewFilesPaused=1\nStartNextFile=0\nNewVersionCheck=0\nIncomingDir=%s\nTempDir=%s\nMaxUpload=%d\nMaxDownload=%d\nMaxConnections=%d\n[ExternalConnect]\nAcceptExternalConnections=1\nECAddress=127.0.0.1\nECPort=%d\nECPassword=%x\nUPnPECEnabled=0\n[AmuleApi]\nEnabled=0\n[WebServer]\nEnabled=0\n", tcp, udp, incoming, temp, e.options.UploadKB, e.options.DownloadKB, e.options.Connections, ec, digest)
	// Only private configuration files are changed; existing engine metadata stays intact.
	for name, data := range map[string]string{"amule.conf": cfg, "amuleapi.conf": fmt.Sprintf("[Server]\nBindAddress=127.0.0.1\nPort=%d\n[EC]\nHost=127.0.0.1\nPort=%d\nPasswordMD5=%x\n", api, ec, digest)} {
		path := filepath.Join(e.cfg.StateDir, name)
		if err = os.WriteFile(path, []byte(data), 0600); err != nil {
			return err
		}
		if err = os.Chmod(path, 0600); err != nil {
			return err
		}
	}
	roots := []string{e.cfg.DownloadDir}
	vols, _ := filepath.Glob("/vol[0-9]*")
	for _, v := range vols {
		if real, err := filepath.EvalSymlinks(v); err == nil {
			roots = append(roots, real)
		}
	}
	if err = os.WriteFile(filepath.Join(e.cfg.StateDir, "allowed-remote-dirs.dat"), []byte(strings.Join(roots, "\n")+"\n"), 0600); err != nil {
		return err
	}
	apiBin := filepath.Join(filepath.Dir(e.cfg.Binary), "amuleapi")
	env := []string{"HOME=" + e.cfg.StateDir, "XDG_CONFIG_HOME=" + e.cfg.StateDir, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt", "CURL_CA_BUNDLE=/etc/ssl/certs/ca-certificates.crt"}
	setter := exec.CommandContext(c, apiBin, "--config-dir="+e.cfg.StateDir, "--set-admin-pass-stdin")
	setter.Env = env
	setter.Stdin = strings.NewReader(e.password + "\n")
	setter.Stdout = io.Discard
	setter.Stderr = io.Discard
	if err = setter.Run(); err != nil {
		return errors.New("无法初始化 ED2K 私有凭据")
	}
	for _, args := range [][]string{{e.cfg.Binary, "--config-dir=" + e.cfg.StateDir}, {apiBin, "--config-dir=" + e.cfg.StateDir, "--bind=127.0.0.1", "--http-port=" + fmt.Sprint(api), "--no-log-file"}} {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = e.cfg.StateDir
		cmd.Env = env
		var stderr cappedOutput
		cmd.Stdout = &stderr
		cmd.Stderr = &stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
		if err = cmd.Start(); err != nil {
			return errors.New("无法启动应用自带 ED2K 引擎")
		}
		done := make(chan struct{})
		p.commands = append(p.commands, cmd)
		p.waits = append(p.waits, done)
		go func() {
			_ = cmd.Wait()
			p.diagnosticMu.Lock()
			for _, line := range strings.Split(stderr.String(), "\n") {
				lower := strings.ToLower(line)
				if !strings.Contains(lower, "password") && !strings.Contains(lower, "token") && !strings.Contains(lower, "secret") && !strings.Contains(lower, "cookie") && !strings.Contains(lower, "authorization") && !strings.Contains(line, e.password) {
					p.diagnostics += filepath.Base(cmd.Path) + ": " + line + "; "
				}
			}
			p.diagnosticMu.Unlock()
			close(done)
			p.once.Do(func() { close(p.done) })
		}()
		if len(p.commands) == 1 {
			until := time.Now().Add(3 * time.Second)
			for {
				conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", ec), 100*time.Millisecond)
				if err == nil {
					conn.Close()
					break
				}
				if time.Now().After(until) {
					return errors.New("ED2K 核心控制端口未就绪")
				}
				select {
				case <-c.Done():
					return c.Err()
				case <-time.After(50 * time.Millisecond):
				}
			}
		}
	}
	e.endpoint = fmt.Sprintf("http://127.0.0.1:%d", api)
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-c.Done():
			return c.Err()
		case <-p.done:
			p.diagnosticMu.Lock()
			diagnostic := p.diagnostics
			p.diagnosticMu.Unlock()
			return fmt.Errorf("ED2K 引擎启动时退出：%s", diagnostic)
		case <-deadline.C:
			return errors.New("ED2K 引擎启动超时")
		case <-tick.C:
			var h struct {
				EC    bool `json:"ec_connected"`
				Ready bool `json:"snapshot_ready"`
			}
			if e.request(c, "GET", "health", nil, &h) != nil || !h.EC || !h.Ready {
				continue
			}
			if err = e.login(c); err != nil {
				return err
			}
			if err = e.preferences(c, e.options); err != nil {
				return err
			}
			// Resume state is loaded offline. Pause every old task before allowing connections.
			var page struct {
				Downloads []struct {
					Hash string `json:"hash"`
				} `json:"downloads"`
			}
			for offset := 0; ; offset += 100 {
				if err = e.request(c, "GET", fmt.Sprintf("downloads?limit=100&offset=%d", offset), nil, &page); err != nil {
					return err
				}
				for _, t := range page.Downloads {
					if err = e.request(c, "PATCH", "downloads/"+t.Hash, map[string]string{"action": "pause"}, nil); err != nil {
						if completionRace(err) {
							if _, ok := e.completedDownload(c, t.Hash); ok {
								continue
							}
						}
						return err
					}
				}
				if len(page.Downloads) < 100 {
					break
				}
			}
			if err = e.request(c, "PATCH", "preferences", map[string]any{"connection": map[string]any{"ed2k_enabled": true, "kad_enabled": true}}, nil); err != nil {
				return err
			}
			success = true
			return nil
		}
	}
}
func (e *Engine) stopProcess() error {
	p := e.process
	if p == nil {
		return nil
	}
	defer p.lock.Close()
	for i := len(p.commands) - 1; i >= 0; i-- {
		cmd := p.commands[i]
		done := p.waits[i]
		select {
		case <-done:
			continue
		default:
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	return nil
}
