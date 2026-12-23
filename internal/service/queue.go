// Package service manages Ollacode's persistent background jobs.
package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

// Queue stores reviews under the same project key as src/queue.js.
// Launch must start a queue-worker in dir and return after spawning it.
// Run defaults to the Go provider client. Models comes from config.WorkerModels.
type Queue struct {
	Home   config.Home
	Dir    string
	Models *jscompat.Value
	Limit  int64
	Launch func(dir, id string) error
	Run    func(context.Context, string, provider.Request) (provider.Result, error)
	Notify func(string)
}

var jobID = regexp.MustCompile("^[a-f0-9]{12}$")

const launchTimeout = 30 * time.Second

// Keep object order (including completion order) and unknown fields on resume.
type job struct{ *jscompat.Value }

func (j job) state() string { return j.Get("state").Text() }

func (j job) save(file string) error {
	_ = j.Set("updated", time.Now().UnixMilli())
	return atomicfile.Write(file, j.Bytes(), 0600)
}

func readJob(file string) (job, error) {
	raw, err := atomicfile.Read(file)
	if err != nil {
		return job{}, err
	}
	v, err := jscompat.Parse(raw)
	if err != nil {
		return job{}, err
	}
	j := job{v}
	if j.Kind() != jscompat.Object || j.Get("reports").Kind() != jscompat.Object || j.Get("id").Text()+".json" != filepath.Base(file) {
		return job{}, errors.New("작업 기록 오류")
	}
	// Recovery is a view of the stored state. Reading a job never rewrites it.
	switch j.state() {
	case "진행":
		pid, _ := j.Get("pid").Num()
		if pid <= 0 || pid > 1<<32-1 || float64(int(pid)) != pid || !alive(int(pid)) {
			_ = j.Set("state", "중단")
		}
	case "대기":
		updated, ok := j.Get("updated").Num()
		if ok && float64(time.Now().UnixMilli())-updated > float64(launchTimeout.Milliseconds()) {
			_ = j.Set("state", "중단")
		}
	}
	return j, nil
}

func listJobs(dir string) (string, error) {
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	type row struct {
		updated float64
		text    string
	}
	var rows []row
	for _, file := range files {
		id, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok || !jobID.MatchString(id) {
			continue
		}
		j, err := readJob(filepath.Join(dir, file.Name()))
		if err != nil {
			rows = append(rows, row{0, file.Name() + " · 기록 오류 · 0/3"})
			continue
		}
		updated, _ := j.Get("updated").Num()
		rows = append(rows, row{updated, fmt.Sprintf("%s · %s · %d/3", id, j.state(), len(j.Get("reports").Keys()))})
	}
	if len(rows) == 0 {
		return "작업 없음", nil
	}
	sort.SliceStable(rows, func(i, k int) bool { return rows[i].updated > rows[k].updated })
	lines := make([]string, len(rows))
	for i, r := range rows {
		lines[i] = r.text
	}
	return strings.Join(lines, "\n"), nil
}

func (j job) show() string {
	lines := []string{j.state(), j.Get("goal").Text()}
	reports, failures := j.Get("reports"), j.Get("errors")
	for _, p := range reports.Keys() {
		lines = append(lines, p+" · "+reports.Get(p).Text())
	}
	for _, p := range failures.Keys() {
		lines = append(lines, failures.Get(p).Text())
	}
	return jscompat.StripVT(strings.Join(lines, "\n"))
}

// Command handles add, list, show, cancel and resume. Only add and resume launch work.
func (q Queue) Command(input string) (string, error) {
	dir, err := q.Home.Storage(q.Dir, "queue")
	if err != nil {
		return "", err
	}
	args := strings.Fields(input)
	if len(args) == 0 || args[0] == "list" {
		return listJobs(dir)
	}
	action := args[0]
	var id, goal string
	if action == "add" {
		goal = strings.TrimSpace(strings.TrimSpace(input)[3:])
		if goal == "" {
			return "", errors.New("/queue add 검토 요청")
		}
		id = atomicfile.UUID()[24:]
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
	} else {
		if len(args) < 2 || !jobID.MatchString(args[1]) {
			return "", errors.New("작업 ID를 확인하세요.")
		}
		id = args[1]
	}
	file := filepath.Join(dir, id+".json")
	switch action {
	case "show":
		j, err := readJob(file)
		if err != nil {
			return "", err
		}
		return j.show(), nil
	case "cancel":
		var state string
		err := withJobLock(file, func() error {
			j, err := readJob(file)
			if err != nil {
				return err
			}
			state = j.state()
			if state == "진행" || state == "대기" {
				return atomicfile.Write(file+".stop", []byte("stop"), 0600)
			}
			return nil
		})
		if err != nil {
			return "", err
		}
		return id + " · " + state, nil
	case "add", "resume":
		if q.Launch == nil {
			return "", errors.New("큐 워커 실행 함수가 필요합니다.")
		}
		if err := withJobLock(file, func() error { return q.enqueue(file, id, goal) }); err != nil {
			return "", err
		}
		if err := q.Launch(q.Dir, id); err != nil {
			return "", err
		}
		return id, nil
	default:
		return "", errors.New("실패·중단·취소한 작업만 재개할 수 있습니다.")
	}
}

// launchLock also excludes 2.0.22 launchers, which only understand .launch.
func launchLock(path string) error {
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) > launchTimeout {
		b, err := atomicfile.Read(path)
		if err != nil {
			return err
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		if pid <= 0 || !alive(pid) {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(strconv.Itoa(os.Getpid()))
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

func (q Queue) enqueue(file, id, goal string) error {
	if err := launchLock(file + ".launch"); err != nil {
		return err
	}
	defer os.Remove(file + ".launch")
	j := job{jscompat.NewObject()}
	if goal != "" {
		if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				return os.ErrExist
			}
			return err
		}
		models := q.Models
		if models == nil {
			models = jscompat.NewObject()
		}
		_ = j.Set("id", id)
		_ = j.Set("goal", goal)
		_ = j.Set("models", models)
		_ = j.Set("reports", jscompat.NewObject())
		_ = j.Set("limit", q.Limit)
	} else {
		var err error
		j, err = readJob(file)
		if err != nil {
			return err
		}
		switch j.state() {
		case "실패", "중단", "취소":
		default:
			return errors.New("실패·중단·취소한 작업만 재개할 수 있습니다.")
		}
		if j.Get("goal").Text() == "" {
			return errors.New("/queue add 검토 요청")
		}
	}
	if err := os.Remove(file + ".stop"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = j.Set("started", time.Now().UnixMilli())
	_ = j.Set("state", "대기")
	_ = j.Set("errors", jscompat.NewObject())
	return j.save(file)
}

// Lock a stable sidecar, never the JSON file replaced by atomicfile.Write.
func withJobLock(file string, fn func() error) error {
	f, err := os.OpenFile(file+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockJob(f); err != nil {
		return err
	}
	defer unlockJob(f)
	return fn()
}
