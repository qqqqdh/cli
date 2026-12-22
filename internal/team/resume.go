package team

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Resume validates a stopped team before asking Retry to continue it.
func Resume(ctx context.Context, root, id string, opt Options) (*Run, error) {
	if !teamID.MatchString(id) || opt.Home == "" || opt.Confirm == nil || opt.Launch == nil {
		return nil, errors.New("팀 ID 또는 실행 설정 오류")
	}
	root, err := jscompat.Realpath(root)
	if err != nil {
		return nil, err
	}
	store, err := opt.Home.Storage(root, "teams")
	if err != nil {
		return nil, err
	}
	base, err := os.OpenRoot(store)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	dir, err := mailDir(base, id)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	r := &Run{root: root, dir: filepath.Join(store, id), opt: opt, patches: map[string]string{}}
	if err := r.restore(ctx, dir); err != nil {
		return nil, err
	}
	return r, r.Retry(ctx)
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
		return err
	}
	s := &r.state
	if err = json.Unmarshal(data, s); err != nil {
		return err
	}
	if s.Status != "중단" || len(s.History) == 0 || s.History[len(s.History)-1] != s.Status || s.Base == "" || s.Workers == nil || s.Reports == nil || len(s.Tasks) != len(workers) || len(s.Plan) != len(workers) || s.Current != "" || len(s.Remaining) != 0 || s.ReviewedTree != "" {
		return invalid
	}
	if _, err = s.Plan.Waves(); err != nil {
		return err
	}
	delivered := 0
	for key, seen := range s.MailSeen {
		if !seen || key == "" {
			return invalid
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
		return invalid
	}
	r.mail.seen = s.MailSeen
	latest := map[string]*attempt{}
	for _, a := range s.Attempts {
		if a == nil || !slices.Contains(workers, a.Provider) || a.Started <= 0 || a.Ended < a.Started || latest[a.Provider] != nil && latest[a.Provider].Error == "" {
			return invalid
		}
		latest[a.Provider] = a
	}
	if len(latest) != len(s.Workers) {
		return invalid
	}
	for i, name := range workers {
		task := s.Plan[name]
		if task.After == nil || jscompat.Trim(task.Task) == "" || task.Task != s.Tasks[i] || jscompat.Len(task.Task) > 4000 {
			return invalid
		}
		a, ran := latest[name]
		_, reported := s.Reports[name]
		if ran != reported || ran && (s.Workers[name] == nil || *s.Workers[name] != *a) {
			return invalid
		}
		if !ran {
			continue
		}
		for _, dep := range task.After {
			if latest[dep] == nil || latest[dep].Error != "" {
				return invalid
			}
		}
	}
	if _, err = cleanBase(ctx, r.root, s.Base); err != nil {
		return err
	}
	common, err := git(ctx, r.root, "", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	for _, name := range append(slices.Clone(workers), "merged") {
		tree, err := mailDir(dir, name)
		if err != nil {
			return err
		}
		tree.Close()
		meta, err := git(ctx, r.path(name), "", "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel", "HEAD")
		if err != nil {
			return err
		}
		if meta != common+filepath.ToSlash(r.path(name))+"\n"+s.Base+"\n" {
			return invalid
		}
		if name == "merged" {
			_, err = cleanBase(ctx, r.path(name), s.Base)
			return err
		}
		a := latest[name]
		if a == nil || a.Error != "" {
			if _, err := dir.Lstat(name + ".patch"); !errors.Is(err, os.ErrNotExist) {
				return invalid
			}
			continue
		}
		patch, err := read(name + ".patch")
		if err != nil {
			return err
		}
		diff, err := r.staged(ctx, name)
		if err != nil {
			return err
		}
		if diff != string(patch) {
			return invalid
		}
		r.patches[name] = diff
	}
	return nil
}
