// Package team plans independent edits in three worktrees.
package team

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

var workers = []string{"claude", "codex", "antigravity"}

type Task struct {
	Task  string   `json:"task"`
	After []string `json:"after"`
}

type Plan map[string]Task

const assignment = `Split the goal into exactly three independently editable tasks, one per worker (claude, codex, antigravity), each producing actual file changes in distinct files. Include paths, shared API signatures and acceptance tests. Each worktree starts at HEAD. Only predecessor reports, not their files, are shared. Prefer parallel tasks; list dependencies only when needed.`

const prompt = `Inspect this repository without edits. ` + assignment + ` Return only JSON {"claude":{"task":"...","after":[]},"codex":{"task":"...","after":[]},"antigravity":{"task":"...","after":["codex"]}}. Goal: `

// PlanTeam accepts a provider.Client.Run method or a test runner.
func PlanTeam(ctx context.Context, goal, cwd, model string, run func(context.Context, string, provider.Request) (provider.Result, error)) (Plan, error) {
	if jscompat.Trim(goal) == "" {
		return nil, errors.New("/team auto 목표")
	}
	r, err := run(ctx, "claude", provider.Request{Dir: cwd, Model: model, Access: provider.Read, Prompt: prompt + goal})
	if err != nil {
		return nil, err
	}
	return ParsePlan(r.Text)
}

func ParsePlan(text string) (Plan, error) {
	const fence = "```"
	text = jscompat.Trim(jscompat.StripVT(text))
	if strings.HasPrefix(text, fence) {
		text = text[len(fence):]
		if len(text) >= 4 && strings.EqualFold(text[:4], "json") {
			text = text[4:]
		}
	}
	v, err := jscompat.Parse([]byte(jscompat.Trim(strings.TrimSuffix(text, fence))))
	if err != nil {
		return nil, err
	}
	p := Plan{}
	for _, name := range workers {
		entry := v.Get(name)
		raw, after := entry.Get("task").Text(), entry.Get("after")
		task := Task{Task: jscompat.Trim(raw), After: []string{}}
		if task.Task == "" || jscompat.Len(raw) > 4000 || after.Kind() != jscompat.Array {
			return nil, errors.New("분담 형식 오류 · " + name)
		}
		for _, item := range after.Items() {
			dep := item.Text()
			if !slices.Contains(workers, dep) {
				return nil, errors.New("분담 형식 오류 · " + name)
			}
			if !slices.Contains(task.After, dep) {
				task.After = append(task.After, dep)
			}
		}
		p[name] = task
	}
	if _, err := p.Waves(); err != nil {
		return nil, err
	}
	return p, nil
}

// Waves preserves provider order among jobs ready at the same time.
func (p Plan) Waves() ([][]string, error) {
	var waves [][]string
	done := map[string]bool{}
	for len(done) < len(workers) {
		var ready []string
		for _, name := range workers {
			if _, ok := p[name]; !ok {
				return nil, errors.New("분담 형식 오류 · " + name)
			}
			if !done[name] && !slices.ContainsFunc(p[name].After, func(dep string) bool { return !done[dep] }) {
				ready = append(ready, name)
			}
		}
		if len(ready) == 0 {
			return nil, errors.New("순환 의존성 · 작업 분담을 다시 생성하세요.")
		}
		waves = append(waves, ready)
		for _, name := range ready {
			done[name] = true
		}
	}
	return waves, nil
}

type Job struct {
	Name, Patch string
	Err         error
}

// ExecutePlan waits only for direct dependencies, then returns all outcomes in wave order.
func ExecutePlan(ctx context.Context, p Plan, work func(context.Context, string, int) (string, error)) ([]Job, error) {
	return executePlan(ctx, p, work, nil)
}

func executePlan(ctx context.Context, p Plan, work func(context.Context, string, int) (string, error), local func(string) bool) ([]Job, error) {
	waves, err := p.Waves()
	if err != nil {
		return nil, err
	}
	names := slices.Concat(waves...)
	jobs := make([]Job, len(names))
	done := make(map[string]chan struct{}, len(names))
	wait := make([]chan struct{}, len(names))
	// Serialize local inference in topological order without turning a failed
	// independent job into a failed dependency.
	var lastLocal chan struct{}
	for i, name := range names {
		jobs[i].Name = name
		done[name] = make(chan struct{})
		if local != nil && local(name) {
			wait[i], lastLocal = lastLocal, done[name]
		}
	}
	for i, name := range names {
		go func() {
			defer close(done[name])
			if wait[i] != nil {
				<-wait[i]
			}
			for _, dep := range p[name].After {
				<-done[dep]
				if err := jobs[slices.Index(names, dep)].Err; err != nil {
					jobs[i].Err = err
					return
				}
			}
			if err := ctx.Err(); err != nil {
				jobs[i].Err = err
				return
			}
			jobs[i].Patch, jobs[i].Err = work(ctx, name, slices.Index(workers, name))
		}()
	}
	for _, ch := range done {
		<-ch
	}
	return jobs, nil
}
