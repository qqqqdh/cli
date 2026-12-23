package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

func testQueue(t *testing.T) Queue {
	t.Helper()
	return Queue{Home: config.Home(t.TempDir()), Dir: t.TempDir(), Launch: func(dir, id string) error { return nil }}
}

func command(t *testing.T, q Queue, input string) string {
	t.Helper()
	got, err := q.Command(input)
	if err != nil {
		t.Fatal(input, err)
	}
	return got
}

func jobPath(t *testing.T, q Queue, id string) string {
	t.Helper()
	dir, err := q.Home.Storage(q.Dir, "queue")
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, id+".json")
}

func TestQueueResume(t *testing.T) {
	q := testQueue(t)
	q.Limit = 5000
	q.Models, _ = jscompat.Parse([]byte(`{"claude":{"model":"a","effort":"high"},"codex":"b"}`))
	if got := command(t, q, "list"); got != "작업 없음" {
		t.Fatal(got)
	}
	id := command(t, q, "add check me")
	var calls atomic.Int32
	var online atomic.Bool
	q.Run = func(ctx context.Context, p string, r provider.Request) (provider.Result, error) {
		calls.Add(1)
		if r.Access != provider.Read || r.Dir != q.Dir || !strings.HasSuffix(r.Prompt, ". check me") || config.MeterFrom(ctx) == nil {
			t.Errorf("request: %+v", r)
		}
		if p == "claude" {
			if r.Model != "a" || r.Effort != "high" {
				t.Errorf("model: %+v", r)
			}
			if !online.Load() {
				return provider.Result{}, errors.New("offline")
			}
			return provider.Result{Text: "\x1b[31mrestored\x1b[0m"}, nil
		}
		if p == "codex" && r.Model != "b" {
			t.Errorf("model: %+v", r)
		}
		return provider.Result{Text: "done"}, nil
	}
	if got, err := q.Work(t.Context(), id); got != "실패" || err != nil {
		t.Fatal(got, err)
	}
	if got := command(t, q, "list"); got != id+" · 실패 · 2/3" {
		t.Fatal(got)
	}
	if got := command(t, q, "show "+id); !strings.Contains(got, "claude · offline") {
		t.Fatal(got)
	}
	q.Models = nil
	online.Store(true)
	command(t, q, "resume "+id)
	if _, err := q.Command("resume " + id); err == nil {
		t.Fatal("duplicate resume")
	}
	if got, err := q.Work(t.Context(), id); got != "완료" || err != nil {
		t.Fatal(got, err)
	}
	if got := command(t, q, "show "+id); !strings.HasSuffix(got, "claude · restored") || strings.Contains(got, "offline") {
		t.Fatal(got)
	}
	next := command(t, q, "add stop")
	command(t, q, "cancel "+next)
	if got, err := q.Work(t.Context(), next); got != "취소" || err != nil || calls.Load() != 4 {
		t.Fatal(got, err, calls.Load())
	}
}

func TestQueueRecovery(t *testing.T) {
	q := testQueue(t)
	for _, cmd := range []string{"show ../oops", "resume 1234567890AB", "add", "cancel"} {
		if _, err := q.Command(cmd); err == nil {
			t.Fatal(cmd)
		}
	}
	id := command(t, q, "add task")
	file := jobPath(t, q, id)
	for _, tc := range []struct {
		state string
		pid   int
		age   int64
		want  string
	}{
		{"진행", os.Getpid(), 60000, "진행"}, {"진행", -1, 0, "중단"}, {"대기", 0, 100, "대기"}, {"대기", 0, 31000, "중단"},
	} {
		raw := fmt.Sprintf(`{"id":%q,"state":%q,"pid":%d,"updated":%d,"goal":"task","reports":{},"models":{},"extra":9}`, id, tc.state, tc.pid, time.Now().UnixMilli()-tc.age)
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if got := command(t, q, "show "+id); got != tc.want+"\ntask" {
			t.Fatal(got)
		}
		if b, _ := os.ReadFile(file); string(b) != raw {
			t.Fatal("read changed disk")
		}
	}
	command(t, q, "resume "+id)
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), `"extra":9`) {
		t.Fatal(string(b))
	}
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := command(t, q, "list"); got != id+".json · 기록 오류 · 0/3" {
		t.Fatal(got)
	}
	if _, err := q.Command("resume " + id); err == nil {
		t.Fatal("corrupt job resumed")
	}
	if b, _ := os.ReadFile(file); string(b) != "{" {
		t.Fatal("corrupt job changed")
	}
}
