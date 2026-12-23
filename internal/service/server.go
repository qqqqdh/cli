package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/session"
	"github.com/qqqqdh/ollacode/internal/team"
)

// Server processes three-part team assignments for one project. The worker
// edits separate Git worktrees and stops at review, never applying a patch.
type Server struct {
	Home   config.Home
	Dir    string
	Models *jscompat.Value
	Limit  int64
	Launch func(dir string) error
	Run    func(context.Context, string, provider.Request) (provider.Result, error)
	Notify func(string)
	Idle   time.Duration
}

func (s Server) storage() (string, error) {
	dir, err := s.Home.Storage(s.Dir, "service")
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0700)
}

func readTask(file string) (job, error) {
	data, err := atomicfile.Read(file)
	if err != nil {
		return job{}, err
	}
	v, err := jscompat.Parse(data)
	if err != nil {
		return job{}, err
	}
	// Text returns "" for non-strings. Do not mistake a damaged team ID for
	// a never-dispatched assignment, or an invalid isolation value for native.
	teamID, mode := v.Get("team"), v.Get("isolation")
	if v.Get("id").Text()+".json" != filepath.Base(file) ||
		v.Get("lines").Kind() != jscompat.Array || v.Get("goal").Kind() != jscompat.String ||
		v.Get("state").Kind() != jscompat.String ||
		(teamID != nil && !validTeam.MatchString(teamID.Text())) ||
		(mode != nil && mode.Text() != "native" && mode.Text() != "docker") {
		return job{}, errors.New("서비스 작업 기록 오류")
	}
	return job{v}, nil
}

func saveTask(file string, j job) error {
	return atomicfile.Write(file, j.Bytes(), 0600)
}

func running(dir string) int {
	b, err := atomicfile.Read(filepath.Join(dir, "pid"))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 || int64(pid) > 1<<32-1 || !alive(pid) {
		return 0
	}
	return pid
}

func (s Server) tasks(dir string) ([]job, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var tasks []job
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !jobID.MatchString(id) {
			continue
		}
		j, err := readTask(filepath.Join(dir, e.Name()))
		if err != nil {
			if s.Notify != nil {
				s.Notify("서비스 작업 기록 오류 · " + e.Name() + " · 형식 확인")
			}
			continue
		}
		tasks = append(tasks, j)
	}
	sort.SliceStable(tasks, func(a, b int) bool {
		x, _ := tasks[a].Get("created").Num()
		y, _ := tasks[b].Get("created").Num()
		return x < y
	})
	return tasks, nil
}

func (s Server) start(ctx context.Context, dir string) (string, error) {
	if pid := running(dir); pid != 0 {
		return fmt.Sprintf("이미 실행 중 %d", pid), nil
	}
	if s.Launch == nil {
		return "", errors.New("서비스 워커 실행 함수가 필요합니다.")
	}
	if err := s.Launch(s.Dir); err != nil {
		return "", err
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for range 100 {
		if pid := running(dir); pid != 0 {
			return fmt.Sprintf("서버 시작 %d", pid), nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-tick.C:
		}
	}
	return "", errors.New("서버 시작 실패")
}

func parts(goal string) ([]string, error) {
	tasks := strings.Split(goal, "|")
	if len(tasks) == 3 {
		for i := range tasks {
			tasks[i] = jscompat.Trim(tasks[i])
		}
		if tasks[0] != "" && tasks[1] != "" && tasks[2] != "" {
			return tasks, nil
		}
	}
	return nil, errors.New("service submit 작업A | 작업B | 작업C")
}

func submit(dir, goal string) (string, error) {
	if _, err := parts(goal); err != nil {
		return "", err
	}
	mode, err := provider.Isolation()
	if err != nil {
		return "", err
	}
	id := atomicfile.UUID()[24:]
	j := job{jscompat.NewObject()}
	_ = j.Set("id", id)
	_ = j.Set("state", "대기")
	_ = j.Set("goal", session.Mask(goal))
	_ = j.Set("isolation", mode)
	_ = j.Set("created", time.Now().UnixMilli())
	_ = j.Set("lines", jscompat.NewArray())
	file := filepath.Join(dir, id+".json")
	err = withJobLock(file, func() error {
		if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				return os.ErrExist
			}
			return err
		}
		return saveTask(file, j)
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// Command accepts the portion of a CLI command following "service".
func (s Server) Command(ctx context.Context, input string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	input = jscompat.Trim(input)
	if input == "" {
		input = "status"
	}
	args := strings.FieldsFunc(input, jscompat.IsSpace)
	dir, err := s.storage()
	if err != nil {
		return "", err
	}
	switch args[0] {
	case "autostart":
		return s.autostart(args[1:])
	case "status":
		pid := running(dir)
		lines := []string{"서버 꺼짐"}
		if pid != 0 {
			lines[0] = fmt.Sprintf("실행 중 %d", pid)
		}
		jobs, err := s.tasks(dir)
		if err != nil {
			return "", err
		}
		for _, j := range jobs {
			state := j.state()
			if state == "진행" && pid == 0 {
				state = "중단"
			}
			lines = append(lines, j.Get("id").Text()+" · "+state+" · "+j.Get("team").Text()+" "+jscompat.Cut(j.Get("goal").Text(), 80))
		}
		return strings.Join(lines, "\n"), nil
	case "start":
		return s.start(ctx, dir)
	case "stop":
		if running(dir) != 0 {
			err = atomicfile.Write(filepath.Join(dir, "stop"), []byte("stop"), 0600)
		}
		return "현재 작업 후 서버 종료", err
	case "submit":
		return submit(dir, jscompat.Trim(input[6:]))
	}
	if len(args) < 2 || !jobID.MatchString(args[1]) {
		return "", errors.New("service start | stop | status | submit A | B | C | show ID | send ID 지시 | cancel ID | retry ID")
	}
	file := filepath.Join(dir, args[1]+".json")
	j, err := readTask(file)
	if err != nil {
		return "", err
	}
	switch args[0] {
	case "show":
		lines := []string{j.state(), j.Get("goal").Text()}
		for _, v := range j.Get("lines").Items() {
			lines = append(lines, v.Text())
		}
		return jscompat.StripVT(strings.Join(lines, "\n")), nil
	case "cancel":
		return "취소 요청", atomicfile.Write(file+".cancel", []byte("cancel"), 0600)
	case "send":
		if len(args) > 2 && (j.state() == "대기" || j.state() == "진행") {
			msg := strings.Join(args[2:], " ")
			if err := withJobLock(file, func() error {
				f, err := os.OpenFile(file+".messages", os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
				if err != nil {
					return err
				}
				_, err = f.WriteString(jscompat.Cut(session.Mask(msg), 1500) + "\n")
				return errors.Join(err, f.Close())
			}); err != nil {
				return "", err
			}
			if id := j.Get("team").Text(); id != "" {
				if text, err := team.Post(s.Home, s.Dir, id, "all", msg); err == nil {
					return text, nil
				}
			}
			return "다음 모델 호출에서 전달", nil
		}
	case "retry":
		if j.state() == "실패" || j.state() == "취소" || j.state() == "진행" && running(dir) == 0 {
			return submit(dir, j.Get("goal").Text())
		}
	}
	return "", errors.New("작업 상태나 명령 확인 필요")
}
