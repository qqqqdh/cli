package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"time"
)

type clipBuffer struct{ b bytes.Buffer }

func (w *clipBuffer) Write(p []byte) (int, error) {
	if len(p) > maxImageBytes-w.b.Len() {
		return 0, errors.New("클립보드 이미지 크기 제한 초과")
	}
	return w.b.Write(p)
}

// Helpers have fixed executable paths and arguments, never derived from input.
// Keep the project out of the helper's working directory and bound stdout.
func clipOutput(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	var out clipBuffer
	cmd.Stdout = &out
	cmd.Dir = filepath.Dir(cmd.Path)
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || out.b.Len() == 0 {
		return nil, errors.New("클립보드 PNG를 읽지 못했습니다. 이미지와 시스템 도구를 확인하세요.")
	}
	return out.b.Bytes(), nil
}
