package xunleiengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (e *Engine) CredentialStatus() (bool, string, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, err := readProductSecret(e.cfg.SecretFile, e.cfg.BundledSecretFile)
	return err == nil && len(strings.TrimSpace(string(b))) >= 32, e.cfg.AuthURL, e.cfg.AppID
}

// SaveProductSecret never returns the credential. An initialized SDK keeps its
// current login until application restart; an uninitialized SDK may retry now.
func (e *Engine) SaveProductSecret(secret string) (bool, error) {
	secret = strings.TrimSpace(secret)
	if len(secret) < 32 || len(secret) > 4096 || strings.ContainsAny(secret, "\r\n\x00") {
		return false, errors.New("产品 Secret 必须为 32–4096 字节的单行内容")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.cfg.SecretFile == "" {
		return false, errors.New("迅雷凭据保存路径不可用")
	}
	dir := filepath.Dir(e.cfg.SecretFile)
	if os.MkdirAll(dir, 0700) != nil {
		return false, errors.New("无法创建授权配置目录")
	}
	f, err := os.CreateTemp(dir, ".credential-*")
	if err != nil {
		return false, errors.New("无法保存授权配置")
	}
	name := f.Name()
	defer os.Remove(name)
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.WriteString(secret)
	}
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err == nil {
		err = ce
	}
	if err == nil {
		err = os.Rename(name, e.cfg.SecretFile)
	}
	if err != nil {
		return false, errors.New("无法保存授权配置")
	}
	e.lastError = nil
	e.retryAfter = time.Time{}
	return e.initialized, nil
}

