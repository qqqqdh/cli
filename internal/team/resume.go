package team

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func (r *Run) provider(name string) string {
	if a := r.state.Workers[name]; a != nil {
		return a.Provider
	}
	return name
}
func (r *Run) assignments() string {
	var lines []string
	for i, name := range workers {
		if r.patches[name] == "" {
			lines = append(lines, name+" → "+r.state.Roster.label(r.provider(name))+" · "+r.state.Tasks[i])
		}
	}
	return strings.Join(lines, "\n")
}

// A process exit releases the OS lock even when the last state still says 작업 중.
func (r *Run) lock() (*os.File, error) {
	dir, err := os.OpenRoot(r.dir)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := dir.OpenFile("run.lock", os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockTeam(f); err != nil {
		f.Close()
		return nil, errors.Join(errors.New("다른 세션이 팀을 사용 중입니다"), err)
	}
	return f, nil
}

// Open reloads under an exclusive lock. The caller must release it after the command.
func Open(ctx context.Context, root, id string, opt Options, previous *Run) (*Run, func(), error) {
	r, dir, err := openRunDir(root, id, opt)
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	lock, err := r.lock()
	if err != nil {
		return nil, nil, err
	}
	if err = r.restore(ctx, dir, previous); err != nil {
		lock.Close()
		return nil, nil, err
	}
	return r, func() { lock.Close() }, nil
}

func openRunDir(root, id string, opt Options) (*Run, *os.Root, error) {
	if !teamID.MatchString(id) || opt.Home == "" || opt.Launch == nil || opt.Confirm == nil {
		return nil, nil, errors.New("팀 ID와 실행 설정을 확인하세요.")
	}
	root, err := jscompat.Realpath(root)
	if err != nil {
		return nil, nil, err
	}
	base, err := opt.Home.Storage(root, "teams")
	if err != nil {
		return nil, nil, err
	}
	if rel, err := filepath.Rel(root, base); err == nil && filepath.IsLocal(rel) {
		return nil, nil, errors.New("팀 저장소는 프로젝트 밖에 있어야 합니다")
	}
	store, err := os.OpenRoot(base)
	if err != nil {
		return nil, nil, err
	}
	defer store.Close()
	dir, err := mailDir(store, id)
	if err != nil {
		return nil, nil, err
	}
	// Git reports physical paths even if the temporary home starts with /var.
	physical, err := filepath.EvalSymlinks(dir.Name())
	if err != nil {
		dir.Close()
		return nil, nil, err
	}
	r := &Run{dir: physical, root: root, opt: opt, patches: map[string]string{}}
	return r, dir, nil
}

// Reuse Open's validation without taking the caller's run.lock a second time.
// Never restore into the live run or replace the assignments being confirmed.
func (r *Run) checkStopped(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	current, dir, err := openRunDir(r.root, filepath.Base(r.dir), r.opt)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := current.restore(ctx, dir, nil); err != nil {
		return err
	}
	if current.root != r.root || current.dir != r.dir || current.Status() != "중단" ||
		current.stateHash != r.stateHash || !maps.Equal(current.patches, r.patches) {
		return errors.New("중단 기록 또는 패치가 변경되었습니다. 팀 상태를 다시 확인하세요.")
	}
	return ctx.Err()
}

func (r *Run) restore(ctx context.Context, dir *os.Root, previous *Run) error {
	raw, err := dir.ReadFile("state.json")
	if err != nil {
		return err
	}
	s := &r.state
	bad := errors.New("팀 상태와 작업 폴더가 일치하지 않습니다. /team show ID로 확인하세요.")
	if json.Unmarshal(raw, s) != nil || !s.Mail.valid() || s.Base == "" || len(s.Tasks) != len(workers) || s.Workers == nil || s.Reports == nil || len(s.History) == 0 {
		return bad
	}
	if s.Roster.validate() != nil || s.Roster != nil && s.Mail == nil {
		return bad
	}
	r.stateHash = sha256.Sum256(raw)
	waves, err := s.Plan.Waves()
	if err != nil {
		return err
	}
	order := slices.Concat(waves...)
	if len(s.Remaining) > len(order) || !slices.Equal(order[len(order)-len(s.Remaining):], s.Remaining) {
		return bad
	}
	switch s.Status {
	case "중단", "작업 중", "검토 보류", "적용 대기", "검증 실패":
		if len(s.Remaining) != 0 || s.Current != "" {
			return bad
		}
	case "통합 중", "충돌 또는 통합 실패", "통합 실패":
		if len(s.Remaining) == 0 || s.Current != s.Remaining[0]+".patch" {
			return bad
		}
	default:
		return errors.New("재개할 수 없는 팀 상태입니다.")
	}
	if _, err = cleanBase(ctx, r.root, s.Base); err != nil {
		return err
	}
	common, err := git(ctx, r.root, "", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	for i, name := range append(slices.Clone(workers), "merged") {
		child, err := mailDir(dir, name)
		if err != nil {
			return err
		}
		if name != "merged" {
			_, err = readMail(child, ".ollacode-"+filepath.Base(r.dir)+".inbox")
		}
		child.Close()
		if err != nil {
			return fmt.Errorf("%s 수신함 확인 실패: %w", name, err)
		}
		path := r.path(name)
		info, err := git(ctx, path, "", "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel", "--absolute-git-dir", "HEAD", "--abbrev-ref", "HEAD")
		if err != nil {
			return err
		}
		fields := strings.Split(strings.TrimSpace(info), "\n")
		if len(fields) != 5 || filepath.Clean(fields[0]) != filepath.Clean(strings.TrimSpace(common)) || filepath.Clean(fields[1]) != filepath.Clean(path) || fields[3] != s.Base || fields[4] != "HEAD" {
			return bad
		}
		// A copied .git pointer must not redirect staging to a sibling worktree.
		if filepath.Dir(fields[2]) != filepath.Join(fields[0], "worktrees") {
			return bad
		}
		link, err := os.ReadFile(filepath.Join(fields[2], "gitdir"))
		if err != nil || filepath.Clean(strings.TrimSpace(string(link))) != filepath.Join(path, ".git") {
			return bad
		}
		if name == "merged" {
			continue
		}
		if s.Tasks[i] == "" || s.Tasks[i] != s.Plan[name].Task || !slices.Contains(workers, r.provider(name)) {
			return bad
		}
		a := s.Workers[name]
		if a == nil || a.Ended == 0 || a.Error != "" {
			if s.Status != "작업 중" && s.Status != "중단" {
				return bad
			}
			// A retry would overwrite an unrecorded patch.
			if _, err := dir.Lstat(name + ".patch"); !errors.Is(err, os.ErrNotExist) {
				return bad
			}
			if a != nil && a.Ended == 0 {
				a.Error = "이전 실행 중단"
			}
			continue
		}
		patch, err := dir.ReadFile(name + ".patch")
		if err != nil {
			return err
		}
		staged, err := r.staged(ctx, name, nil)
		if err != nil {
			return err
		}
		if staged != string(patch) {
			return bad
		}
		r.patches[name] = staged
	}
	r.mail.seen = maps.Clone(s.Receipts)
	// Older snapshots mixed poll errors into messages. Delivered lines
	// always start with a sender, even when their body quotes an error.
	s.Messages = slices.DeleteFunc(s.Messages, func(line string) bool {
		return strings.HasPrefix(line, mailErrorPrefix)
	})
	r.mail.history = slices.Clone(s.Messages)
	switch s.Status {
	case "작업 중", "중단":
		if _, err = cleanBase(ctx, r.path("merged"), s.Base); err != nil {
			return err
		}
		s.Status = "중단"
	case "통합 중":
		// The process may have stopped between git apply and the next state write.
		merged := r.path("merged")
		pending := r.patches[s.Remaining[0]]
		files, err := git(ctx, merged, "", "ls-files", "-u")
		if err != nil {
			return err
		}
		if files != "" {
			s.Status = "충돌 또는 통합 실패"
		} else if _, err = git(ctx, merged, pending, "apply", "--check", "--index", "-"); err == nil {
			s.Status = "통합 실패"
		} else if _, err = git(ctx, merged, pending, "apply", "--reverse", "--check", "--index", "-"); err == nil {
			s.Remaining = s.Remaining[1:]
			s.Current = ""
			s.Status = "검토 보류"
			if len(s.Remaining) > 0 {
				s.Status = "통합 실패"
				s.Current = s.Remaining[0] + ".patch"
			}
		} else {
			return bad
		}
	case "적용 대기":
		if previous != nil && previous.dir == r.dir {
			before, err := json.MarshalIndent(previous.state, "", "  ")
			if err == nil && bytes.Equal(before, raw) {
				r.reviewed = previous.reviewed
			}
		}
	}
	return ctx.Err()
}

// Resume continues the last safe phase and always requires fresh review before applying.
func (r *Run) Resume(ctx context.Context) error {
	switch r.Status() {
	case "중단", "통합 실패":
		return r.Retry(ctx)
	case "충돌 또는 통합 실패":
		return r.Finish(ctx)
	case "검증 실패":
		return errors.New("검증 실패 · /team verify 또는 /team isolated로 재검증하세요.")
	default:
		return r.Review(ctx)
	}
}
