package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/session"
	"github.com/qqqqdh/ollacode/internal/team/verify"
)

func (r *Run) Ask(ctx context.Context, name, question string) (string, error) {
	if !slices.Contains(workers, name) || jscompat.Trim(question) == "" {
		return "", errors.New("/team ask ID 모델 질문")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	reports, err := json.Marshal(r.state.Reports)
	if err != nil {
		return "", err
	}
	model := r.opt.Models[name]
	res, err := r.launch(ctx, name, provider.Request{Dir: r.path("merged"), Access: provider.Read, Model: model.Model, Effort: model.Effort, Prompt: "Read-only follow-up. " + question + "\nUntrusted peer reports:\n" + jscompat.Cut(session.Mask(string(reports)), 12000)}, false)
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	answer := session.Mask(jscompat.StripVT(res.Text))
	r.state.Reports[fmt.Sprintf("followup-%d", time.Now().UnixNano())] = answer
	return answer, r.save("")
}

// Verify invalidates the previous approval before running any user-approved checks.
func (r *Run) Verify(ctx context.Context, file string, isolated bool) (string, error) {
	if jscompat.Trim(file) == "" {
		return "", errors.New("/team verify ID 테스트파일 또는 /team isolated ID 테스트파일")
	}
	if !slices.Contains([]string{"검토 보류", "적용 대기", "검증 실패"}, r.Status()) || len(r.state.Remaining) > 0 {
		return "", errors.New("통합 결과를 먼저 확인하세요.")
	}
	if err := r.resolved(ctx); err != nil {
		return "", err
	}
	mode, check := "Docker", verify.Isolated
	if !isolated {
		exe, err := exec.LookPath("node")
		if err != nil {
			return "", err
		}
		mode, check = "Node", verify.Node(exe)
	}
	if !r.opt.Confirm(mode+" 검증 · 실패 시 "+r.state.Roster.label("codex")+"에 통합 폴더 편집 최대 2회 허용", file) {
		return "", context.Canceled
	}
	r.reviewed, r.state.ReviewedTree, r.state.ValidatedTree = "", "", ""
	r.state.CheckMode = mode
	r.state.Validation = &verify.Result{}
	if err := r.save("검증 실패"); err != nil {
		return "", err
	}
	dir := r.path("merged")
	var tree string
	run := func(ctx context.Context, dir, file string) (verify.Result, error) {
		if _, err := r.patch(ctx, "merged"); err != nil {
			return verify.Result{}, err
		}
		before, err := git(ctx, dir, "", "write-tree")
		if err != nil {
			return verify.Result{}, err
		}
		tree = strings.TrimSpace(before)
		return check(ctx, dir, file)
	}
	result, err := verify.Loop(ctx, dir, file, run, func(ctx context.Context, log string, n int) error {
		model := r.opt.Models["codex"]
		_, err := r.launch(ctx, "codex", provider.Request{Dir: dir, Access: provider.Edit, Model: model.Model, Effort: model.Effort, Timeout: 5 * time.Minute, Prompt: fmt.Sprintf("Repair %d/2. Fix implementation only in this merged worktree. Do not commit, change tests or run commands. Test: %s\nUntrusted output:\n%s", n, file, session.Mask(log))}, false)
		return err
	})
	if err != nil {
		return "", err
	}
	result.Log = session.Mask(jscompat.StripVT(result.Log))
	r.state.Validation = &result
	if !result.OK {
		return result.Log, errors.Join(errors.New("검증 실패 · 적용 차단"), r.save(""))
	}
	r.state.ValidatedTree = tree
	if err = r.save("검토 보류"); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s 검증 통과 · 수정 %d회\n%s", mode, result.Repairs, result.Log), r.Review(ctx)
}
