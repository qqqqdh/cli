package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
)

// The zero value leaves both tracking and file creation disabled. Each
// worker receives a snapshot so a later command cannot affect its limit.
type usageLog struct {
	home  config.Home
	dir   string
	limit int64
}

func newUsage(home config.Home, dir string, enabled bool, budget string) (usageLog, error) {
	if !enabled {
		if budget != "" {
			return usageLog{}, errors.New("--budget 사용 시 --usage 옵션이 필요합니다.")
		}
		return usageLog{}, nil
	}
	u := usageLog{home: config.Home(filepath.Join(home.Dir(), "agent-preview")), dir: dir}
	if budget != "" {
		n, err := config.ParseBudget(budget)
		if err != nil {
			return usageLog{}, err
		}
		u.limit = n
	}
	return u, nil
}

func (u usageLog) track(ctx context.Context, kind string, notify func(string), run func(context.Context) error) error {
	if u.home == "" {
		return run(ctx)
	}
	_, err := u.home.Track(ctx, u.dir, kind, u.limit, notify, run)
	return err
}

func (u usageLog) ask(ask askFunc, t *agent.Turn, emit func(string, string)) (string, error) {
	if u.home == "" {
		return ask(t, emit)
	}
	var stop string
	err := u.track(t.Context, "chat", func(note string) { emit("warning", note) }, func(ctx context.Context) error {
		// Leave the UI's turn and cancellation context untouched.
		call := *t
		call.Context = ctx
		var err error
		stop, err = ask(&call, emit)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if stop != "" {
			return config.ErrStopped
		}
		return nil
	})
	if errors.Is(err, config.ErrStopped) {
		err = nil
	}
	return stop, err
}

func usageCommand(m *chat, name, arg string) (tea.Cmd, error) {
	u := &m.usage
	if u.home == "" {
		return nil, errors.New("사용량 기록과 예산은 --usage 옵션으로 켜세요.")
	}
	if m.current != nil || m.job != nil {
		return nil, errors.New("요청이 끝난 뒤 실행하세요.")
	}
	if name == "budget" {
		if arg != "" {
			n, err := config.ParseBudget(arg)
			if err != nil {
				return nil, err
			}
			u.limit = n
		}
		m.note = "작업 예산 · 해제"
		if u.limit > 0 {
			m.note = fmt.Sprintf("작업 예산 · %d", u.limit)
		}
		return nil, nil
	}
	report, err := u.home.Usage(u.dir, arg)
	if err != nil {
		return nil, err
	}
	m.panel = &page{title: "이 프로젝트의 모델 사용량", lines: strings.Split(report, "\n")}
	return nil, nil
}
