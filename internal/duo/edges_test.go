package duo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

func edits(pairs ...string) []map[string]string {
	list := []map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		list = append(list, map[string]string{"path": pairs[i], "content": pairs[i+1]})
	}
	return list
}

// editServer lets the model read three files and then propose writes. meddle runs
// between the two, while the stage waits for the model.
func editServer(t *testing.T, writes func(i int) []map[string]string, meddle func(who string, i int)) string {
	var mu sync.Mutex
	asked := map[string]int{}
	inspect := say(t, map[string]any{"status": "INSPECT", "paths": []string{"a.txt", "b.txt", "new.txt"}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		_, _ = io.Copy(io.Discard, q.Body)
		part := strings.Split(q.URL.Path, "/")
		mu.Lock()
		asked[part[1]+part[2]]++
		n := asked[part[1]+part[2]]
		mu.Unlock()
		if n == 1 {
			_, _ = io.WriteString(w, inspect.body)
			return
		}
		i, _ := strconv.Atoi(part[2])
		meddle(part[1], i)
		inner, _ := json.Marshal(map[string]any{"status": "OK", "report": "보고", "writes": writes(i)})
		_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "message": map[string]any{"content": string(inner)}})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func editTask(dir string) Task {
	return Task{Prompt: "작업", Dir: dir, Model: "m:1", Role: "architect", Access: provider.Edit}
}

func editConfig(t *testing.T, host string, i int) *jscompat.Value {
	return value(t, map[string]any{"ollamaHost": host + "/go/" + strconv.Itoa(i), "numCtx": 4096, "keepAlive": "5m"})
}

// TestChangedWhileModelAnswersMatch changes files after the model has read them. What
// someone else did stays, and so do the edits that were saved before the refused one.
func TestChangedWhileModelAnswersMatch(t *testing.T) {
	t.Parallel()
	const again = "기존 파일을 다시 확인해야 합니다: "
	start := []change{{"a.txt", "1"}, {"b.txt", "1"}}
	cases := []struct {
		name   string
		meddle func(dir string) error
		writes []map[string]string
		fail   string
		files  map[string]string
	}{
		{"nothing", func(string) error { return nil }, edits("a.txt", "A", "b.txt", "B", "new.txt", "N"), "", map[string]string{"a.txt": "A", "b.txt": "B", "new.txt": "N"}},
		{"first changed", func(dir string) error { return os.WriteFile(filepath.Join(dir, "a.txt"), []byte("2"), 0o600) },
			edits("a.txt", "A", "b.txt", "B"), again + "a.txt", map[string]string{"a.txt": "2", "b.txt": "1"}},
		{"second changed", func(dir string) error { return os.WriteFile(filepath.Join(dir, "b.txt"), []byte("2"), 0o600) },
			edits("a.txt", "A", "b.txt", "B", "new.txt", "N"), again + "b.txt", map[string]string{"a.txt": "A", "b.txt": "2"}},
		{"removed", func(dir string) error { return os.Remove(filepath.Join(dir, "b.txt")) },
			edits("a.txt", "A", "b.txt", "B"), again + "b.txt", map[string]string{"a.txt": "A"}},
		{"added", func(dir string) error { return os.WriteFile(filepath.Join(dir, "new.txt"), []byte("2"), 0o600) },
			edits("a.txt", "A", "new.txt", "N"), again + "new.txt", map[string]string{"a.txt": "A", "b.txt": "1", "new.txt": "2"}},
		{"now a folder", func(dir string) error {
			b := filepath.Join(dir, "b.txt")
			return errors.Join(os.Remove(b), os.Mkdir(b, 0o700), os.WriteFile(filepath.Join(b, "c"), []byte("2"), 0o600))
		}, edits("a.txt", "A", "b.txt", "B"), "32 KiB 이하의 텍스트 파일이 필요합니다.", map[string]string{"a.txt": "A", filepath.Join("b.txt", "c"): "2"}},
		{"same file twice", func(string) error { return nil }, edits("a.txt", "A", "a.txt", "AA", "b.txt", "B"), again + "a.txt", map[string]string{"a.txt": "A", "b.txt": "1"}},
	}
	roots := map[string]string{"go": t.TempDir(), "js": t.TempDir()}
	host := editServer(t, func(i int) []map[string]string { return cases[i].writes }, func(who string, i int) {
		if err := cases[i].meddle(filepath.Join(roots[who], strconv.Itoa(i))); err != nil {
			t.Error(cases[i].name, err)
		}
	})
	var forJS []localCase
	var got []row
	for i, c := range cases {
		dir := filepath.Join(roots["go"], strconv.Itoa(i))
		apply(t, dir, start)
		report, err := Local(context.Background(), editConfig(t, host, i), editTask(dir))
		if text(err) != c.fail {
			t.Errorf("%s: %v", c.name, err)
		}
		if files := tree(t, dir); !reflect.DeepEqual(files, c.files) {
			t.Errorf("%s: %v", c.name, files)
		}
		got = append(got, row{report, text(err)})
		if err != nil {
			got[i][0] = nil
		}
		forJS = append(forJS, localCase{Files: start, Prompt: "작업", Access: "edit", Role: "architect", Observed: []string{}, Satisfied: true})
	}
	want := js(t, row{"local", host, roots["js"], forJS})[0].Items()
	for i, c := range cases {
		same(t, c.name, got[i], want[i])
		same(t, "files "+c.name, tree(t, filepath.Join(roots["go"], strconv.Itoa(i))), tree(t, filepath.Join(roots["js"], strconv.Itoa(i))))
	}
}

// TestStopWhileModelAnswers checks that an answer which arrives after the stop is not saved.
func TestStopWhileModelAnswers(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	asked := false
	host := editServer(t, func(int) []map[string]string { return edits("a.txt", "A", "new.txt", "N") }, func(string, int) { asked = true; cancel() })
	dir := t.TempDir()
	apply(t, dir, []change{{"a.txt", "1"}, {"b.txt", "1"}})
	_, err := Local(ctx, editConfig(t, host, 0), editTask(dir))
	if !errors.Is(err, context.Canceled) || !asked {
		t.Error(err, asked)
	}
	if files := tree(t, dir); !reflect.DeepEqual(files, map[string]string{"a.txt": "1", "b.txt": "1"}) {
		t.Error(files)
	}
}

// stopWhen is stopped as soon as reached is true.
type stopWhen struct {
	context.Context
	reached func() bool
}

func (c stopWhen) Err() error {
	if c.reached() {
		return context.Canceled
	}
	return nil
}

// TestStopBetweenFiles checks that a stop keeps the saved file and leaves the next ones alone.
func TestStopBetweenFiles(t *testing.T) {
	t.Parallel()
	host := editServer(t, func(int) []map[string]string { return edits("a.txt", "A", "new.txt", "N", "b.txt", "B") }, func(string, int) {})
	dir := t.TempDir()
	apply(t, dir, []change{{"a.txt", "1"}, {"b.txt", "1"}})
	ctx := stopWhen{context.Background(), func() bool {
		data, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
		return string(data) == "A"
	}}
	if _, err := Local(ctx, editConfig(t, host, 0), editTask(dir)); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if files := tree(t, dir); !reflect.DeepEqual(files, map[string]string{"a.txt": "A", "b.txt": "1"}) {
		t.Error(files)
	}
}

// TestStoppedSprintsMatch stops a sprint during each stage, whether the participant then
// reports success or an error. The caller gets the reason itself, no later stage starts
// and the edits made so far stay.
func TestStoppedSprintsMatch(t *testing.T) {
	t.Parallel()
	stop := errors.New("사용자가 멈춤")
	var cases []runCase
	for k := range 5 {
		for _, fail := range []string{"", "프로그램 종료"} {
			steps := []step{{Text: "DUO_STATUS: OK"}, {Text: "DUO_STATUS: OK"}, {Text: "DUO_STATUS: OK", Edits: []change{{"a.txt", "A"}}},
				{Text: "VERDICT: APPROVED", Edits: []change{{"b.txt", "B"}, {"new.txt", "N"}}}, {Text: "VERDICT: APPROVED"}}
			for i := range steps {
				if steps[i].Edits == nil {
					steps[i].Edits = []change{}
				}
			}
			steps[k].Stop, steps[k].Fail = stop.Error(), fail
			cases = append(cases, runCase{Name: "duo_sprint", Files: []change{{"a.txt", "1"}, {"b.txt", "1"}}, Input: map[string]any{"goal": "작업"}, Config: map[string]any{}, Steps: steps})
		}
	}
	jsRoot, goRoot := t.TempDir(), t.TempDir()
	var got []row
	for i, c := range cases {
		dir := filepath.Join(goRoot, strconv.Itoa(i))
		apply(t, dir, c.Files)
		ctx, cancel := context.WithCancelCause(context.Background())
		calls, stages := 0, row{}
		_, err := Run(ctx, c.Name, value(t, c.Input), Options{Dir: dir, Config: value(t, c.Config),
			Progress: func(s string, n int) error { stages = append(stages, row{s, n}); return nil },
			Run: func(context.Context, string, Task) (string, error) {
				s := c.Steps[calls]
				calls++
				apply(t, dir, s.Edits)
				if s.Stop != "" {
					cancel(stop)
				}
				if s.Fail != "" {
					return "", errors.New(s.Fail)
				}
				return s.Text, nil
			}})
		cancel(nil)
		k := i / 2
		if err != stop || calls != k+1 {
			t.Error(i, err, calls)
		}
		files := map[string]string{"a.txt": "1", "b.txt": "1"}
		if k >= 2 {
			files["a.txt"] = "A"
		}
		if k >= 3 {
			files["b.txt"], files["new.txt"] = "B", "N"
		}
		if now := tree(t, dir); !reflect.DeepEqual(now, files) {
			t.Error(i, now)
		}
		got = append(got, row{text(err), calls, stages})
	}
	want := js(t, row{"run", jsRoot, cases})[0].Items()
	if len(want) != len(cases) {
		t.Fatalf("JS answered %d of %d cases", len(want), len(cases))
	}
	for i, w := range want {
		w := w.Items() // report, error, calls, stages
		same(t, strconv.Itoa(i), got[i], row{w[1], len(w[2].Items()), w[3]})
		same(t, "files "+strconv.Itoa(i), tree(t, filepath.Join(goRoot, strconv.Itoa(i))), tree(t, filepath.Join(jsRoot, strconv.Itoa(i))))
	}
}

// TestLateEditIsNotSuccess checks a participant who edits and reports success after the
// time limit.
func TestLateEditIsNotSuccess(t *testing.T) {
	t.Parallel()
	dir, calls := t.TempDir(), 0
	apply(t, dir, []change{{"a.txt", "1"}})
	_, err := Run(context.Background(), "duo_sprint", value(t, map[string]any{"goal": "작업"}), Options{Dir: dir, Config: value(t, map[string]any{"duoStageTimeoutMs": 300}),
		Run: func(ctx context.Context, _ string, _ Task) (string, error) {
			if calls++; calls == 3 {
				apply(t, dir, []change{{"a.txt", "A"}})
				<-ctx.Done()
			}
			return "DUO_STATUS: OK", nil
		}})
	if !errors.Is(err, errTimeout) || calls != 3 {
		t.Fatal(err, calls)
	}
	for _, part := range []string{"담당 구현 (antigravity) 실패", "완료된 단계: 설계 및 분담 (antigravity), 계획 리뷰 (codex)", "부분 변경"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("%q is missing: %v", part, err)
		}
	}
	if files := tree(t, dir); files["a.txt"] != "A" || len(files) != 1 {
		t.Error(files)
	}
}
