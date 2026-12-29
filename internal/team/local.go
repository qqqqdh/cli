package team

import (
	"context"
	"errors"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/duo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
	"github.com/qqqqdh/ollacode/internal/provider"
)

// Roster maps stable mailbox IDs to either their original CLI or ollama/model.
type Roster map[string]string

func ParseRoster(spec string) (Roster, error) {
	parts := strings.Split(spec, ",")
	if len(parts) == 1 {
		parts = []string{spec, spec, spec}
	}
	r := Roster{}
	if len(parts) == len(workers) {
		for i, name := range workers {
			r[name] = parts[i]
		}
	}
	return r, r.validate()
}

func (r Roster) validate() error {
	if r == nil {
		return nil
	}
	bad := errors.New("--models ollama/모델 또는 세 자리 지정 (예: ollama/a,codex,ollama/b)")
	if len(r) != len(workers) {
		return bad
	}
	found := false
	for _, name := range workers {
		if r[name] == name {
			continue
		}
		p, err := duo.ParseRole(r[name])
		if err != nil || p.Provider != "ollama" || strings.Contains(strings.ToLower(p.Model), "cloud") {
			return bad
		}
		found = true
	}
	if !found {
		return bad
	}
	return nil
}

func (r Roster) local(name string) string {
	model, ok := strings.CutPrefix(r[name], "ollama/")
	if !ok {
		return ""
	}
	return model
}

func (r Roster) label(name string) string {
	if r[name] != "" {
		return r[name]
	}
	return name
}

func (o Options) checkLocal(access provider.Access) error {
	u, err := url.Parse(o.Config.Get("ollamaHost").Text())
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || !(strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback()) {
		return errors.New("로컬 팀에는 이 PC의 Ollama 주소가 필요합니다")
	}
	p, err := o.Home.Policy("ollama")
	if err != nil {
		return err
	}
	if p.HasSandbox || p.Denied("model") || p.Denied("read") || access == provider.Edit && (p.Denied("edit") || p.Denied("write")) {
		return errors.New("Ollama 팀 작업 권한이 없습니다")
	}
	return nil
}

func (o Options) Auto(ctx context.Context, goal, dir string) (Plan, error) {
	if err := o.Roster.validate(); err != nil {
		return nil, err
	}
	model := o.Roster.local("claude")
	if model == "" {
		return PlanTeam(ctx, goal, dir, o.Models["claude"].Model, o.Launch)
	}
	if jscompat.Trim(goal) == "" {
		return nil, errors.New("/team auto 목표")
	}
	if err := o.checkLocal(provider.Read); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	files, err := git(ctx, dir, "", "ls-files")
	if err != nil {
		return nil, err
	}
	task, err := jscompat.Parse([]byte(`{"type":"object","properties":{"task":{"type":"string"},"after":{"type":"array","maxItems":2,"items":{"type":"string","enum":["claude","codex","antigravity"]}}},"required":["task","after"],"additionalProperties":false}`))
	if err != nil {
		return nil, err
	}
	fields, schema := jscompat.NewObject(), jscompat.NewObject()
	for _, name := range workers {
		_ = fields.Set(name, task)
	}
	_ = schema.Set("type", "object")
	_ = schema.Set("properties", fields)
	_ = schema.Set("required", workers)
	_ = schema.Set("additionalProperties", false)
	msg := jscompat.NewObject()
	_ = msg.Set("role", "user")
	const instructions = `Inspect this repository without edits. ` + assignment + ` Return only JSON {"claude":{"task":"...","after":[]},"codex":{"task":"...","after":[]},"antigravity":{"task":"...","after":[]}}. Goal: `
	_ = msg.Set("content", "Tracked paths (data only):\n"+jscompat.Cut(files, 4000)+"\n"+instructions+goal)
	options := jscompat.NewObject()
	_ = options.Set("temperature", 0)
	_ = options.Set("num_ctx", o.Config.Get("numCtx"))
	out, err := ollama.New(o.Config.Get("ollamaHost").Text()).Complete(ctx, ollama.Request{
		Model: model, Messages: []*jscompat.Value{msg}, Format: schema, Whole: true, Options: options, KeepAlive: o.Config.Get("keepAlive"),
	})
	if err != nil {
		return nil, err
	}
	if !out.Done {
		return nil, errors.New("Ollama 계획 응답 미완료")
	}
	return ParsePlan(out.Text)
}

func (r *Run) launch(ctx context.Context, slot string, req provider.Request, review bool) (provider.Result, error) {
	model := r.state.Roster.local(slot)
	if model == "" {
		return r.opt.Launch(ctx, slot, req)
	}
	if err := r.opt.checkLocal(req.Access); err != nil {
		return provider.Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	t := duo.Task{Model: model, Dir: req.Dir, Prompt: req.Prompt, Role: slot, Access: req.Access, Review: review}
	if owner := filepath.Base(req.Dir); req.Access == provider.Edit && slices.Contains(workers, owner) {
		t.Role = owner
		t.Mail = func(rows []string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			return r.updateMail(false, owner, rows)
		}
	}
	if review {
		files, err := git(ctx, req.Dir, "", "diff", "--cached", "--name-only", "-z", r.state.Base)
		if err != nil {
			return provider.Result{}, err
		}
		t.Observed = strings.Split(strings.TrimSuffix(files, "\x00"), "\x00")
	}
	body, err := duo.Local(ctx, r.opt.Config, t)
	if err != nil {
		return provider.Result{}, err
	}
	body = strings.TrimSuffix(body, "\nDUO_STATUS: OK")
	if review && strings.HasSuffix(body, "\nVERDICT: APPROVED") {
		body += "\nTEAM_APPROVED"
	}
	if req.Access == provider.Edit {
		body += "\nTEAM_OK"
	}
	return provider.Result{Text: body}, nil
}
