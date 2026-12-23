package team

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Resume validates a stopped team before asking Retry to continue it.
func Resume(ctx context.Context, root, id string, opt Options) (*Run, error) {
	if opt.Confirm == nil || opt.Launch == nil {
		return nil, errors.New("팀 ID 또는 실행 설정 오류")
	}
	r, err := loadStopped(ctx, root, id, opt.Home)
	if err != nil {
		if block, ok := err.(*recoveryBlock); ok {
			return nil, block.error
		}
		return nil, err
	}
	r.opt = opt
	return r, r.Retry(ctx)
}

// loadStopped never receives execution or confirmation callbacks.
func loadStopped(ctx context.Context, root, id string, home config.Home) (*Run, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !teamID.MatchString(id) || home == "" {
		return nil, errors.New("팀 ID 또는 실행 설정 오류")
	}
	root, err := jscompat.Realpath(root)
	if err != nil {
		return nil, blocked("원본 폴더 확인 실패", err)
	}
	store, err := home.Storage(root, "teams")
	if err != nil {
		return nil, blocked("팀 저장소 확인 실패", err)
	}
	base, err := os.OpenRoot(store)
	if err != nil {
		return nil, blocked("팀 저장소 확인 실패", err)
	}
	defer base.Close()
	dir, err := mailDir(base, id)
	if err != nil {
		return nil, blocked("팀 작업 폴더 확인 실패", err)
	}
	defer dir.Close()
	r := &Run{root: root, dir: filepath.Join(store, id), patches: map[string]string{}}
	if err := r.restore(ctx, dir); err != nil {
		return nil, err
	}
	return r, ctx.Err()
}

func (r *Run) restore(ctx context.Context, dir *os.Root) error {
	invalid := errors.New("중단된 팀 기록 또는 작업 폴더 불일치")
	read := func(name string) ([]byte, error) {
		info, err := dir.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, invalid
		}
		return dir.ReadFile(name)
	}
	data, err := read("state.json")
	if err != nil {
		return blocked("state.json 누락 또는 읽기 실패", err)
	}
	s := &r.state
	if err = json.Unmarshal(data, s); err != nil {
		return blocked("state.json 손상", err)
	}
	r.stateHash = sha256.Sum256(data)
	if s.Status != "중단" || len(s.History) == 0 || s.History[len(s.History)-1] != s.Status || s.Base == "" || s.Workers == nil || s.Reports == nil || len(s.Tasks) != len(workers) || len(s.Plan) != len(workers) || s.Current != "" || len(s.Remaining) != 0 || s.ReviewedTree != "" {
		return blocked("중단 상태 불일치", invalid)
	}
	if _, err = s.Plan.Waves(); err != nil {
		return blocked("작업 분담 불일치", err)
	}
	delivered := 0
	for key, seen := range s.MailSeen {
		if !seen || key == "" {
			return blocked("메일함 기록 불일치", invalid)
		}
		if !strings.Contains(key, "\x00") {
			delivered++
		}
	}
	for _, line := range s.Messages {
		if !strings.HasPrefix(line, "메시지 오류 · ") {
			r.mail.history = append(r.mail.history, line)
		}
	}
	if s.MailSeen == nil || delivered != len(r.mail.history) || delivered > 60 {
		return blocked("메일함 기록 불일치", invalid)
	}
	r.mail.seen = s.MailSeen
	workerMismatch := blocked("워커 실행 기록 불일치", invalid)
	latest := map[string]*attempt{}
	for _, a := range s.Attempts {
		if a == nil || !slices.Contains(workers, a.Provider) || a.Started <= 0 || a.Ended < a.Started || latest[a.Provider] != nil && latest[a.Provider].Error == "" {
			return workerMismatch
		}
		latest[a.Provider] = a
	}
	if len(latest) != len(s.Workers) {
		return workerMismatch
	}
	for i, name := range workers {
		task := s.Plan[name]
		if task.After == nil || jscompat.Trim(task.Task) == "" || task.Task != s.Tasks[i] || jscompat.Len(task.Task) > 4000 {
			return workerMismatch
		}
		a, ran := latest[name]
		_, reported := s.Reports[name]
		if ran != reported || ran && (s.Workers[name] == nil || *s.Workers[name] != *a) {
			return workerMismatch
		}
		if !ran {
			continue
		}
		for _, dep := range task.After {
			if latest[dep] == nil || latest[dep].Error != "" {
				return workerMismatch
			}
		}
	}
	if _, err = cleanBase(ctx, r.root, s.Base); err != nil {
		if errors.Is(err, errBaseChanged) {
			return blocked("원본 폴더 변경 또는 HEAD 불일치", err)
		}
		return blocked("원본 저장소 확인 실패", err)
	}
	common, err := git(ctx, r.root, "", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return blocked("원본 저장소 확인 실패", err)
	}
	for _, name := range append(slices.Clone(workers), "merged") {
		treeReason := name + " 작업 폴더 또는 HEAD 불일치"
		tree, err := mailDir(dir, name)
		if err != nil {
			return blocked(treeReason, err)
		}
		// Validate existing inboxes before Retry can launch any workers.
		if name != "merged" {
			_, err = readMail(tree, ".ollacode-"+filepath.Base(r.dir)+".inbox")
		}
		tree.Close()
		if err != nil {
			return blocked(name+" 수신함 크기 초과 또는 확인 실패", err)
		}
		meta, err := git(ctx, r.path(name), "", "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel", "HEAD")
		if err != nil {
			return blocked(treeReason, err)
		}
		if meta != common+filepath.ToSlash(r.path(name))+"\n"+s.Base+"\n" {
			return blocked(treeReason, invalid)
		}
		if name == "merged" {
			if _, err = cleanBase(ctx, r.path(name), s.Base); err != nil {
				return blocked(treeReason, err)
			}
			return nil
		}
		a := latest[name]
		if a == nil || a.Error != "" {
			if _, err := dir.Lstat(name + ".patch"); !errors.Is(err, os.ErrNotExist) {
				return blocked(name+".patch 잔존 또는 확인 실패", invalid)
			}
			continue
		}
		patch, err := read(name + ".patch")
		if err != nil {
			return blocked(name+".patch 누락 또는 읽기 실패", err)
		}
		diff, err := r.staged(ctx, name)
		if err != nil {
			return blocked(name+".patch 비교 실패", err)
		}
		if diff != string(patch) {
			return blocked(name+".patch 불일치", invalid)
		}
		r.patches[name] = diff
	}
	return nil
}
