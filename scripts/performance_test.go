package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/preview"
	"github.com/qqqqdh/ollacode/internal/session"
	"github.com/qqqqdh/ollacode/internal/team"
	"github.com/qqqqdh/ollacode/internal/ui"
)

var workload = flag.String("workload", "", "bench or soak")

func count(t *testing.T, key string, fallback, low, high int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < low || n > high {
		t.Fatal(key, v)
	}
	return n
}

func message(role, content string) convo.Message {
	m := jscompat.NewObject()
	_ = m.Set("role", role)
	_ = m.Set("content", content)
	return m
}

func stats(t *testing.T, data map[string]any) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	data["heapMiB"] = m.HeapAlloc >> 20
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(b))
}

var plan = team.Plan{"claude": {Task: "a"}, "codex": {Task: "b"}, "antigravity": {Task: "c"}}

func TestPerformance(t *testing.T) {
	if *workload != "bench" {
		t.Skip("npm run bench")
	}
	n := count(t, "OLLACODE_BENCH_FILES", 2000, 100, 50000)
	dir := t.TempDir()
	git := func(args ...string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, "git", args...)
		c.Dir = dir
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(b))
		}
		return string(b)
	}
	git("init", "-q")
	git("config", "core.autocrlf", "false")
	start := time.Now()
	write := func(i int, suffix string) {
		path := filepath.Join(dir, fmt.Sprintf("module-%d", i/100), strconv.Itoa(i)+".js")
		if i%100 == 0 {
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(path, fmt.Appendf(nil, "export const n=%d;\n%s", i, suffix), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		write(i, "")
	}
	git("add", ".")
	git("-c", "user.name=test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	setup := time.Since(start).Milliseconds()
	for i := range 100 {
		write(i, "// 한글\n")
	}
	var times [5]int64
	for i := range times {
		start = time.Now()
		s := git("status", "--short")
		if strings.Count(s, " M ") != 100 {
			t.Fatal(s)
		}
		times[i] = time.Since(start).Milliseconds()
	}
	history := make([]convo.Message, 2000)
	for i := range history {
		history[i] = message("tool", strconv.Itoa(i)+" "+strings.Repeat("output ", 600))
	}
	history = append(history, message("user", "next"))
	before := convo.EstimatedTokens(history, nil)
	start = time.Now()
	after := convo.EstimatedTokens(convo.CompactTools(history, 1200), nil)
	compact := time.Since(start).Milliseconds()
	if after >= before || convo.EstimatedTokens(history, nil) != before {
		t.Fatal(before, after)
	}
	start = time.Now()
	jobs := 0
	for jobs < 10000 {
		batch, err := team.ExecutePlan(t.Context(), plan, func(context.Context, string, int) (string, error) { return "ok", nil })
		if err != nil || len(batch) != 3 {
			t.Fatal(batch, err)
		}
		for _, j := range batch {
			if j.Err != nil || j.Patch != "ok" {
				t.Fatal(j)
			}
		}
		jobs += len(batch)
	}
	stats(t, map[string]any{"go": runtime.Version(), "platform": runtime.GOOS, "files": n, "setupMs": setup, "statusMs": times, "previousToolResults": 2000, "estimatedBefore": before, "estimatedAfter": after, "compactMs": compact, "jobs": jobs, "jobsMs": time.Since(start).Milliseconds()})
}

func TestSoak(t *testing.T) {
	if *workload != "soak" {
		t.Skip("npm run test:soak")
	}
	n := count(t, "OLLACODE_SOAK_TURNS", 1000, 10, 1000000)
	dir := t.TempDir()
	h := config.Home(dir)
	st := session.NewStore(h, session.NewVault(h))
	s := session.New(dir, "test")
	history := []convo.Message{message("system", "system")}
	var cp *convo.Checkpoint
	screen := ui.NewScreen(nil)
	screen.Resize(100, 30)
	start := time.Now()
	for i := 1; i <= n; i++ {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		for _, c := range []context.Context{t.Context(), ctx} {
			jobs, err := team.ExecutePlan(c, plan, func(context.Context, string, int) (string, error) { return "ok", nil })
			if err != nil || len(jobs) != 3 {
				t.Fatal(err, jobs)
			}
			for _, j := range jobs {
				if j.Err != c.Err() || c.Err() == nil && j.Patch != "ok" {
					t.Fatal(i, j)
				}
			}
		}
		history = append(history, message("user", fmt.Sprint("한글 ", i)), message("assistant", fmt.Sprint("reply ", i)))
		if i%50 == 0 {
			cp = &convo.Checkpoint{End: len(history) - 2, Summary: fmt.Sprint("summary ", i)}
		}
		if convo.EstimatedTokens(convo.ContextMessages(history, cp), nil) >= 5000 {
			t.Fatal("context", i)
		}
		_, err := h.Track(t.Context(), dir, "soak", 0, nil, func(ctx context.Context) error {
			in, out := 1., 2.
			config.MeterFrom(ctx).Add(config.Call{Provider: "mock", Model: "fixture", Input: &in, Output: &out})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		screen.Apply(preview.Event{Type: "rows", Rows: []preview.Row{{Text: fmt.Sprint("작업 ", i)}, {Text: fmt.Sprint("응답 ", i)}}})
		if i%50 == 0 || i == n {
			_ = s.Doc.Set("messages", jscompat.NewArray(history...))
			if err := st.Save(s); err != nil {
				t.Fatal(err)
			}
			list := st.List(dir, 1)
			if len(list) != 1 || len(list[0].Messages()) != 2*i {
				t.Fatal("session", i)
			}
		}
		if i%1000 == 0 || i == n {
			rows, _, _ := screen.View()
			if !strings.Contains(fmt.Sprint(rows), fmt.Sprint("응답 ", i)) {
				t.Fatal("scrollback", i)
			}
			stats(t, map[string]any{"turns": i, "jobs": i * 6, "elapsedMs": time.Since(start).Milliseconds()})
		}
	}
	log, err := h.Usage(dir, "all")
	if err != nil || strings.Count(log, "soak") != n {
		t.Fatal("usage", err, strings.Count(log, "soak"))
	}
}
