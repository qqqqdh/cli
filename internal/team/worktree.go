package team

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/session"
)

func git(ctx context.Context, dir, input string, args ...string) (string, error) {
	timeout := 90 * time.Second
	if args[0] == "worktree" {
		timeout = 4 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.longpaths=true", "-c", "core.quotePath=false", "--no-pager"}, args...)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		switch strings.ToUpper(key) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_PREFIX":
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", fmt.Errorf("git %s: %w · %s", args[0], err, session.Mask(strings.TrimSpace(string(exit.Stderr))))
	}
	return string(out), err
}

func cleanBase(ctx context.Context, root, base string) (string, error) {
	head, err := git(ctx, root, "", "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	head = strings.TrimSpace(head)
	prefix, err := git(ctx, root, "", "rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	changes, err := git(ctx, root, "", "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(prefix) != "" || changes != "" || base != "" && head != base {
		return "", errors.New("커밋한 Git 루트와 깨끗한 작업 폴더가 필요합니다. 현재 변경을 먼저 보존하세요.")
	}
	return head, nil
}

// Linked worktrees share the object store and registration metadata.
var gitWrites sync.Mutex

func (r *Run) register(ctx context.Context) error {
	gitWrites.Lock()
	defer gitWrites.Unlock()
	for _, name := range append(slices.Clone(workers), "merged") {
		if _, err := git(ctx, r.root, "", "worktree", "add", "--detach", r.path(name), r.state.Base); err != nil {
			return err
		}
	}
	return nil
}

func (r *Run) path(name string) string { return filepath.Join(r.dir, name) }

func (r *Run) patch(ctx context.Context, name string) (string, error) {
	gitWrites.Lock()
	defer gitWrites.Unlock()
	dir := r.path(name)
	head, err := git(ctx, dir, "", "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(head) != r.state.Base {
		return "", errors.New("HEAD 변경 감지")
	}
	prefix := ":(exclude).ollacode-" + filepath.Base(r.dir)
	paths := []string{"--", ".", prefix + ".inbox*", prefix + ".outbox*"}
	if _, err := git(ctx, dir, "", append([]string{"add", "-A"}, paths...)...); err != nil {
		return "", err
	}
	return r.staged(ctx, name, paths)
}

func (r *Run) staged(ctx context.Context, name string, paths []string) (string, error) {
	dir := r.path(name)
	diff, err := git(ctx, dir, "", append([]string{"diff", "--cached", "--binary", "--full-index", "--no-color", "--no-ext-diff", "--no-textconv", r.state.Base}, paths...)...)
	if err != nil {
		return "", err
	}
	if diff == "" {
		return "", errors.New("변경 없음")
	}
	return diff, nil
}

func (r *Run) integrate(ctx context.Context) error {
	for len(r.state.Remaining) > 0 {
		name := r.state.Remaining[0]
		r.state.Current = name + ".patch"
		if err := r.save("통합 중"); err != nil {
			return err
		}
		if _, err := git(ctx, r.path("merged"), r.patches[name], "apply", "--3way", "--index", "-"); err != nil {
			// A failed command without conflicted index entries must not skip a patch.
			if files, checkErr := git(ctx, r.path("merged"), "", "ls-files", "-u"); checkErr != nil || files == "" {
				return errors.Join(err, checkErr, r.save("통합 실패"))
			}
			return errors.Join(err, r.save("충돌 또는 통합 실패"))
		}
		r.state.Remaining = r.state.Remaining[1:]
	}
	r.state.Current = ""
	return r.Review(ctx)
}

// Finish resumes after the user has resolved and staged the conflicting patch.
func (r *Run) Finish(ctx context.Context) error {
	if r.state.Status != "충돌 또는 통합 실패" || len(r.state.Remaining) == 0 {
		return errors.New("충돌 상태를 확인하세요.")
	}
	if err := r.resolved(ctx); err != nil {
		return err
	}
	if !r.opt.Confirm("수동 해결 확인 · "+r.state.Current, "") {
		return context.Canceled
	}
	// The last conflict goes straight to Review without another patch to set this status.
	r.state.Status = "통합 중"
	r.state.Remaining = r.state.Remaining[1:]
	return r.integrate(ctx)
}

func (r *Run) resolved(ctx context.Context) error {
	files, err := git(ctx, r.path("merged"), "", "ls-files", "-u")
	if err != nil {
		return err
	}
	if files != "" {
		return errors.New("merged 폴더에서 충돌 해결 후 git add 하세요.")
	}
	return nil
}

// Apply uses the reviewed bytes on stdin, never a mutable patch file.
func (r *Run) Apply(ctx context.Context, choose func(string) string) error {
	if err := r.state.Mail.blockers(); err != nil {
		return err
	}
	if r.Status() == "적용 대기" && r.reviewed == "" {
		return errors.New("재시작 후 /team review " + filepath.Base(r.dir) + " 로 다시 검토하세요.")
	}
	if r.state.Status != "적용 대기" || r.reviewed == "" {
		return errors.New("검토 완료된 작업만 적용할 수 있습니다.")
	}
	if _, err := cleanBase(ctx, r.root, r.state.Base); err != nil {
		return err
	}
	if _, err := git(ctx, r.path("merged"), "", "diff", "--cached", "--check", r.state.Base); err != nil {
		return err
	}
	chosen := r.reviewed
	if choose != nil {
		chosen = choose(chosen)
	}
	if chosen == "" {
		return context.Canceled
	}
	label, status := "원본 작업 폴더에 적용", "적용 완료"
	if chosen != r.reviewed {
		if !ApprovedSubset(r.reviewed, chosen) {
			return errors.New("선택 패치 불일치")
		}
		label, status = "부분 적용 · 의존성 및 테스트 재확인 필요", "부분 적용"
	}
	if _, err := git(ctx, r.root, chosen, "apply", "--check", "-"); err != nil {
		return err
	}
	if !r.opt.Confirm(label, chosen) {
		r.state.History = append(r.state.History, "적용 거절")
		return errors.Join(context.Canceled, r.save(""))
	}
	current, err := r.patch(ctx, "merged")
	if err != nil {
		return err
	}
	if current != r.reviewed {
		return errors.New("검토한 변경과 다릅니다. 다시 검토하세요.")
	}
	if _, err := cleanBase(ctx, r.root, r.state.Base); err != nil {
		return err
	}
	if _, err := git(ctx, r.root, chosen, "apply", "-"); err != nil {
		return err
	}
	return r.save(status)
}

func (r *Run) storePatch(name, diff string) error {
	return atomicfile.Write(r.path(name+".patch"), []byte(diff), 0600)
}
