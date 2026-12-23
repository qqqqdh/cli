package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/session"
	"github.com/qqqqdh/ollacode/internal/team"
)

func followups(file string) (string, error) {
	b, err := atomicfile.Read(file + ".messages")
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	text := session.Mask(string(b))
	end := len(text)
	i := end
	left := 4500
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:i])
		left -= utf16.RuneLen(r)
		if left < 0 {
			break
		}
		i -= size
	}
	return text[i:], nil
}

func (s Server) runTeam(ctx context.Context, file string, j job) error {
	tasks, err := parts(j.Get("goal").Text())
	if err != nil {
		return err
	}
	plan := team.Plan{}
	models := map[string]team.Model{}
	next := map[string]string{}
	for i, role := range reviewRoles {
		plan[role.name] = team.Task{Task: tasks[i], After: []string{}}
		m := s.Models.Get(role.name)
		choice := team.Model{Model: m.Text()}
		if m.Kind() == jscompat.Object {
			choice.Model = m.Get("model").Text()
			choice.Effort = m.Get("effort").Text()
		}
		models[role.name] = choice
		next[role.name] = reviewRoles[(i+1)%len(reviewRoles)].name
	}

	// team.Start supplies the worker directory before the first provider call.
	// Persist the team ID before allowing any edit, including parallel calls.
	var once sync.Once
	var assignErr error
	var mu sync.Mutex
	report := func(text string) error {
		mu.Lock()
		defer mu.Unlock()
		logLine(j, text)
		return saveTask(file, j)
	}
	assign := func(dir string) error {
		once.Do(func() {
			id := filepath.Base(dir)
			if !validTeam.MatchString(id) {
				assignErr = errors.New("팀 ID 확인 필요")
				return
			}
			_ = j.Set("team", id)
			assignErr = report(id + " · " + dir)
		})
		return assignErr
	}
	launch := func(ctx context.Context, name string, req provider.Request) (provider.Result, error) {
		if err := assign(filepath.Dir(req.Dir)); err != nil {
			return provider.Result{}, err
		}
		msg, err := followups(file)
		if err != nil {
			return provider.Result{}, err
		}
		if msg != "" {
			req.Prompt += "\nUser messages: " + msg
		}
		if err := ctx.Err(); err != nil {
			return provider.Result{}, err
		}
		if req.Access != provider.Edit {
			return s.Run(ctx, name, req)
		}
		if err := report(name + " · 시작"); err != nil {
			return provider.Result{}, err
		}
		result, err := s.Run(ctx, name, req)
		if err == nil && !strings.HasSuffix(jscompat.Trim(result.Text), "TEAM_OK") {
			err = errors.New("완료 표시 누락")
		}
		if err == nil {
			return result, nil
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "정책") || strings.Contains(err.Error(), "예산") {
			return result, err
		}
		alt := next[name]
		if err := report(name + " 실패 · " + alt + "에 1회 재배정"); err != nil {
			return provider.Result{}, err
		}
		req.Model, req.Effort = models[alt].Model, models[alt].Effort
		return s.Run(ctx, alt, req)
	}
	run, err := team.Start(ctx, s.Dir, plan, team.Options{Home: s.Home, Models: models, Launch: launch,
		Confirm: func(string, string) bool { return ctx.Err() == nil }})
	if run != nil {
		if saveErr := assign(run.Dir()); saveErr != nil {
			return errors.Join(err, saveErr)
		}
	}
	return err
}
