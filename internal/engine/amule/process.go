package amule

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

type managedProcess struct {
	commands     []*exec.Cmd
	waits        []chan struct{}
	done         chan struct{}
	lock         *os.File
	once         sync.Once
	diagnosticMu sync.Mutex
	diagnostics  string
}

func checkBinary(c Config) error {
	for _, p := range []string{c.Binary, filepath.Join(filepath.Dir(c.Binary), "amuleapi")} {
		s, err := os.Stat(p)
		if !filepath.IsAbs(p) || err != nil || s.IsDir() {
			return errors.New("尚未打包官方 aMule 原生引擎")
		}
	}
	if !filepath.IsAbs(c.StateDir) || !filepath.IsAbs(c.DownloadDir) || strings.ContainsAny(c.StateDir+c.DownloadDir, "\r\n\x00") {
		return errors.New("ED2K 独立实例路径无效")
	}
	return nil
}

// Bound subprocess diagnostics in memory; credentials are filtered before use.
type cappedOutput struct{ buffer bytes.Buffer }

func (b *cappedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := 8192 - b.buffer.Len(); remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		_, _ = b.buffer.Write(p)
	}
	return n, nil
}

func (b *cappedOutput) String() string { return b.buffer.String() }

