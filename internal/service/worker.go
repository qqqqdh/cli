package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

var reviewRoles = []struct{ name, focus string }{
	{"claude", "design"}, {"codex", "implementation"}, {"antigravity", "edge cases"},
}

var errReview = errors.New("일부 검토 실패")

// Work claims one waiting job. Provider failures are recorded in the job;
// the returned error is for problems with the job itself.
func (q Queue) Work(ctx context.Context, id string) (string, error) {
	if !jobID.MatchString(id) {
		return "", errors.New("작업 ID를 확인하세요.")
	}
	dir, err := q.Home.Storage(q.Dir, "queue")
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, id+".json")
	var j job
	var limit int64
	err = withJobLock(file, func() error {
		var err error
		j, err = readJob(file)
		if err != nil {
			return err
		}
		if j.state() != "대기" {
			return errors.New("대기 중인 작업이 아닙니다.")
		}
		if j.Get("goal").Text() == "" || j.Get("errors").Kind() != jscompat.Object || j.Get("models").Kind() != jscompat.Object {
			return errors.New("작업 기록 오류")
		}
		if l := j.Get("limit"); l != nil {
			if err := l.Decode(&limit); err != nil || l.Kind() != jscompat.Number || limit < 0 || limit > 1<<53-1 {
				return errors.New("/budget 양의 정수 | off")
			}
		}
		_ = j.Set("pid", os.Getpid())
		_ = j.Set("state", "진행")
		return j.save(file)
	})
	if err != nil {
		return "", err
	}
	if q.Run == nil {
		client := &provider.Client{Home: q.Home, Start: provider.Start}
		q.Run = client.Run
	}
	_, err = q.Home.Track(ctx, q.Dir, "queue "+id, limit, q.Notify, func(ctx context.Context) error {
		return q.review(ctx, file, j)
	})
	state := "완료"
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		state, err = "취소", nil
	case errors.Is(err, errReview):
		state, err = "실패", nil
	case err != nil:
		state = "실패"
	}
	_ = j.Set("state", state)
	if saveErr := j.save(file); saveErr != nil {
		return "", errors.Join(err, saveErr)
	}
	return state, err
}

func stopRequested(file string) error {
	_, err := os.Stat(file + ".stop")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return context.Canceled
}

func (q Queue) review(parent context.Context, file string, j job) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	reports, failures := j.Get("reports"), j.Get("errors")
	if err := stopRequested(file); err != nil {
		// JS checks AbortSignal before each outstanding provider call and
		// includes those errors in "queue show", in worker order.
		if errors.Is(err, context.Canceled) {
			for _, role := range reviewRoles {
				if !reports.Get(role.name).Truthy() {
					_ = failures.Set(role.name, role.name+" · This operation was aborted")
				}
			}
		}
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	type answer struct {
		name, text string
		err        error
	}
	results := make(chan answer, len(reviewRoles))
	pending := 0
	for _, role := range reviewRoles {
		if reports.Get(role.name).Truthy() {
			continue
		}
		m := j.Get("models").Get(role.name)
		req := provider.Request{Dir: q.Dir, Access: provider.Read, Model: m.Text(),
			Prompt: "Read-only review. No edits, delegation or shell. Focus on " + role.focus + ". " + j.Get("goal").Text()}
		if m.Kind() == jscompat.Object {
			req.Model = m.Get("model").Text()
			req.Effort = m.Get("effort").Text()
		}
		pending++
		go func() {
			result, err := q.Run(ctx, role.name, req)
			results <- answer{role.name, result.Text, err}
		}()
	}

	// A single writer saves each completed report, even if a later call fails.
	// Drain cancelled workers before returning so their usage remains in this task.
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	var firstErr error
	for pending > 0 {
		select {
		case <-tick.C:
			if err := stopRequested(file); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				cancel()
				tick.Stop()
			}
		case a := <-results:
			pending--
			if a.err != nil {
				_ = failures.Set(a.name, a.name+" · "+a.err.Error())
			} else {
				_ = reports.Set(a.name, jscompat.StripVT(a.text))
			}
			if err := j.save(file); err != nil && firstErr == nil {
				firstErr = err
				cancel()
			}
		}
	}
	if firstErr != nil {
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := stopRequested(file); err != nil {
		return err
	}
	if len(failures.Keys()) > 0 {
		return errReview
	}
	return nil
}
