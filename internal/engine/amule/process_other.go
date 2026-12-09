//go:build !linux || (!amd64 && !arm64)

package amule

import (
	"context"
	"errors"
)

func (e *Engine) startProcess(context.Context) error {
	return errors.New("aMule 原生引擎仅支持 Linux amd64 / arm64")
}
func (e *Engine) stopProcess() error { return nil }

