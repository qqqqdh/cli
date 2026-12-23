package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/session"
)

var validTeam = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{3}$")

func exists(file string) (bool, error) {
	_, err := os.Stat(file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Serialize stale PID replacement across Go processes. Exclusive creation
// also respects the original JS worker, which only uses the pid file.
func claimServer(dir string) error {
	file := filepath.Join(dir, "pid")
	return withJobLock(file, func() error {
		if running(dir) != 0 {
			return errors.New("이미 실행 중")
		}
		if info, err := os.Lstat(file); err == nil {
			if !info.Mode().IsRegular() || time.Since(info.ModTime()) < 2*time.Second {
				return errors.New("서버 시작 중")
			}
			if _, err := atomicfile.Read(file); err != nil {
				return err
			}
			if err := os.Remove(file); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Remove(filepath.Join(dir, "stop")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.WriteString(strconv.Itoa(os.Getpid()))
		if err = errors.Join(err, f.Close()); err != nil {
			_ = os.Remove(file)
		}
		return err
	})
}

func releaseServer(dir string) error {
	file := filepath.Join(dir, "pid")
	return withJobLock(file, func() error {
		data, err := atomicfile.Read(file)
		if err != nil {
			return err
		}
		if string(data) != strconv.Itoa(os.Getpid()) {
			return errors.New("서비스 PID 변경 감지")
		}
		return os.Remove(file)
	})
}

func (s Server) reviewed(id string) bool {
	if !validTeam.MatchString(id) {
		return false
	}
	dir, err := s.Home.Storage(s.Dir, "teams")
	if err != nil {
		return false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	raw, err := root.ReadFile(filepath.Join(id, "state.json"))
	if err != nil {
		return false
	}
	state, err := jscompat.Parse(raw)
	return err == nil && state.Get("status").Text() == "적용 대기"
}

func logLine(j job, text string) {
	lines := j.Get("lines").Items()
	if len(lines) >= 200 {
		lines = lines[len(lines)-199:]
	}
	line := jscompat.Cut(jscompat.StripVT(session.Mask(text)), 2000)
	_ = j.Set("lines", jscompat.NewArray(append(lines, jscompat.NewString(line))...))
}

// A dispatch may have left edited worktrees. Never dispatch it a second time.
func (s Server) recoverTask(file string, j job) error {
	cancel, err := exists(file + ".cancel")
	if err != nil {
		return err
	}
	id := j.Get("team").Text()
	var state, reason string
	switch {
	case cancel:
		state, reason = "취소", "중단 전 취소 요청 확인"
	case s.reviewed(id):
		state, reason = "검토 완료", "기존 검토 결과 복구 · /team show "+id
	case id == "" && !j.Get("recovered").Truthy():
		state, reason = "대기", "작업 배정 전 중단 · 1회 복구"
		_ = j.Set("recovered", true)
	case id != "":
		state, reason = "실패", "작업 보존 · /team show "+id
	default:
		state, reason = "실패", "작업 보존 · service retry "+j.Get("id").Text()
	}
	_ = j.Set("state", state)
	_ = j.Set("reason", reason)
	logLine(j, reason)
	return saveTask(file, j)
}

// Serve is the only writer of existing service task JSON in this project.
// Commands publish separate message, stop and cancel files.
func (s Server) Serve(ctx context.Context) (err error) {
	dir, err := s.storage()
	if err != nil {
		return err
	}
	if err = claimServer(dir); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, releaseServer(dir)) }()
	tasks, err := s.tasks(dir)
	if err != nil {
		return err
	}
	for _, j := range tasks {
		if j.state() == "진행" {
			if err := s.recoverTask(filepath.Join(dir, j.Get("id").Text()+".json"), j); err != nil {
				return err
			}
		}
	}
	if s.Idle <= 0 {
		s.Idle = 30 * time.Minute
	}
	if s.Run == nil {
		client := &provider.Client{Home: s.Home, Start: provider.Start}
		s.Run = client.Run
	}
	last := time.Now()
	for time.Since(last) < s.Idle {
		if err := ctx.Err(); err != nil {
			return err
		}
		stop, err := exists(filepath.Join(dir, "stop"))
		if stop || err != nil {
			return err
		}
		tasks, err := s.tasks(dir)
		if err != nil {
			return err
		}
		var next job
		for _, j := range tasks {
			if j.state() == "대기" {
				next = j
				break
			}
		}
		if next.Value == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(min(500*time.Millisecond, s.Idle-time.Since(last))):
			}
			continue
		}
		file := filepath.Join(dir, next.Get("id").Text()+".json")
		if err := s.execute(ctx, file, next); err != nil {
			return err
		}
		last = time.Now()
	}
	return nil
}

func (s Server) execute(parent context.Context, file string, j job) error {
	mode, err := provider.Isolation()
	if err != nil {
		return err
	}
	expected := j.Get("isolation").Text()
	if expected == "" {
		expected = "native"
	}
	if mode != expected {
		_ = j.Set("state", "실패")
		logLine(j, "격리 모드가 달라 시작하지 않음")
		return saveTask(file, j)
	}
	_ = j.Set("state", "진행")
	_ = j.Set("started", time.Now().UnixMilli())
	if err := saveTask(file, j); err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	check := func() {
		if stop, err := exists(file + ".cancel"); err != nil {
			cancel(err)
		} else if stop {
			cancel(context.Canceled)
		}
	}
	check()
	if ctx.Err() == nil {
		done := make(chan struct{})
		go func() {
			defer close(done)
			tick := time.NewTicker(300 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					check()
				}
			}
		}()
		_, err = s.Home.Track(ctx, s.Dir, "service "+j.Get("id").Text(), s.Limit, s.Notify, func(ctx context.Context) error {
			return s.runTeam(ctx, file, j)
		})
		check()
		cause := context.Cause(ctx)
		cancel(nil)
		<-done
		if cause != nil {
			err = cause
		}
	} else {
		err = context.Cause(ctx)
	}
	state := "검토 완료"
	if err != nil {
		state = "실패"
		msg := err.Error()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			state = "취소"
			msg = "This operation was aborted"
		}
		logLine(j, strings.TrimSpace(msg))
	}
	_ = j.Set("state", state)
	_ = j.Set("ended", time.Now().UnixMilli())
	return saveTask(file, j)
}
