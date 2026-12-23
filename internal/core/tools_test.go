package core

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/tools"
)

type box struct {
	*client
	cwd, home string
	n         float64
	kept      []map[string]any // read early by a question handler
}

func open(t *testing.T) *box {
	b := &box{cwd: t.TempDir(), home: t.TempDir(), n: 10}
	b.client = dial(t, Options{Home: config.Home(b.home)})
	b.init()
	return b
}

func (b *box) file(name, text string) string {
	b.t.Helper()
	p := filepath.Join(b.cwd, name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		b.t.Fatal(err)
	}
	return p
}

func (b *box) plan(session, tool string, args map[string]any, mode string) map[string]any {
	b.t.Helper()
	b.n++
	b.send(map[string]any{"id": b.n, "method": "tool.plan", "params": map[string]any{"sessionId": session, "runId": "r", "cwd": b.cwd, "tool": tool, "args": args, "mode": mode}})
	m := b.next()
	for m["method"] == "mcp.status" { // sent whenever a server changes
		m = b.next()
	}
	res, ok := m["result"].(map[string]any)
	if !ok {
		b.t.Fatal(m)
	}
	return res
}

// run executes a plan. ask is called while the question is open and returns the answer.
func (b *box) run(session string, plan map[string]any, ask func() map[string]any) map[string]any {
	b.t.Helper()
	b.n++
	id := b.n
	b.send(map[string]any{"id": id, "method": "tool.run", "params": map[string]any{"sessionId": session, "planId": plan["planId"]}})
	for {
		var m map[string]any
		if len(b.kept) > 0 {
			m, b.kept = b.kept[0], b.kept[1:]
		} else {
			m = b.next()
		}
		if m["method"] == "ui.confirm" {
			if ask == nil {
				b.t.Fatal("예상하지 않은 승인 질문")
			}
			a := ask()
			a["planId"] = plan["planId"]
			b.send(map[string]any{"id": m["id"], "result": a})
		}
		if m["id"] == id {
			return m
		}
	}
}

func failed(m map[string]any, code int) bool {
	return contains(m, map[string]any{"error": map[string]any{"code": float64(code)}})
}

func yes() map[string]any { return map[string]any{"allow": true} }

func (b *box) want(p, text string) {
	b.t.Helper()
	got, err := os.ReadFile(p)
	if err != nil || string(got) != text {
		b.t.Fatalf("%s: %q %v, 기대 %q", p, got, err, text)
	}
}

func TestChangedFileIsNotOverwritten(t *testing.T) {
	b := open(t)
	p := b.file("a.txt", "old")
	args := map[string]any{"path": "a.txt", "content": "new"}
	// Changed between plan and run, without a question.
	pl := b.plan("s", "write_file", args, "auto")
	b.file("a.txt", "user")
	if m := b.run("s", pl, nil); !failed(m, codeTool) {
		t.Fatal(m)
	}
	b.want(p, "user")
	// Changed while the question is open.
	pl = b.plan("s", "write_file", args, "ask")
	if m := b.run("s", pl, func() map[string]any { b.file("a.txt", "user 2"); return yes() }); !failed(m, codeTool) {
		t.Fatal(m)
	}
	b.want(p, "user 2")
	// Replaced by a hard link to another file.
	other := b.file("other", "user 2")
	pl = b.plan("s", "write_file", args, "auto")
	os.Remove(p)
	if err := os.Link(other, p); err != nil {
		t.Skip(err)
	}
	if m := b.run("s", pl, nil); !failed(m, codeTool) {
		t.Fatal(m)
	}
	b.want(other, "user 2")
	// Created after a plan for a new file; removed after a plan for an existing one.
	pl = b.plan("s", "write_file", map[string]any{"path": "n.txt", "content": "new"}, "auto")
	n := b.file("n.txt", "user")
	if m := b.run("s", pl, nil); !failed(m, codeTool) {
		t.Fatal(m)
	}
	b.want(n, "user")
	pl = b.plan("s", "write_file", map[string]any{"path": "n.txt", "content": "new"}, "auto")
	os.Remove(n)
	if m := b.run("s", pl, nil); !failed(m, codeTool) {
		t.Fatal(m)
	}
	if _, err := os.Stat(n); !os.IsNotExist(err) {
		t.Fatal("삭제된 파일을 다시 만들었습니다")
	}
}

func TestPlanRunsOnceInItsSession(t *testing.T) {
	b := open(t)
	p := b.file("a.txt", "x")
	args := map[string]any{"path": "a.txt", "old_string": "x", "new_string": "xx"}
	pl := b.plan("s", "edit_file", args, "auto")
	if m := b.run("other", pl, nil); !failed(m, codePlan) {
		t.Fatal(m)
	}
	b.want(p, "x")
	pl = b.plan("s", "edit_file", args, "auto")
	if m := b.run("s", pl, nil); m["error"] != nil {
		t.Fatal(m)
	}
	if m := b.run("s", pl, nil); !failed(m, codePlan) {
		t.Fatal(m)
	}
	b.want(p, "xx")
}

func TestCancelDuringApprovalWritesNothing(t *testing.T) {
	b := open(t)
	p := b.file("a.txt", "old")
	pl := b.plan("s", "write_file", map[string]any{"path": "a.txt", "content": "new"}, "ask")
	m := b.run("s", pl, func() map[string]any {
		b.send(map[string]any{"id": "c", "method": "cancel", "params": map[string]any{"runId": "r"}})
		for { // the answer below arrives after the cancellation
			m := b.next()
			if m["id"] == "c" {
				return yes()
			}
			b.kept = append(b.kept, m)
		}
	})
	if !failed(m, codeCancelled) {
		t.Fatal(m)
	}
	b.want(p, "old")
}

// A cancel that arrives after the file was written cannot take the edit back, so the
// caller has to hear about it: 2.1 alpha said "cancelled" and /undo did not know the edit.
func TestCancelAfterWritingReportsTheEdit(t *testing.T) {
	for _, writes := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		s := &Server{ctx: ctx, out: io.Discard, ready: true, plans: map[string]*plan{}, runs: map[string]*run{}}
		s.plans["p"] = &plan{id: "p", session: "s", run: "r", edits: true, writes: writes, expires: time.Now().Add(time.Minute),
			do: func(context.Context) (tools.Output, error) { cancel(); return tools.Output{Text: "썼음"}, nil }}
		start, err := s.begin(json.RawMessage(`{"sessionId":"s","planId":"p"}`))
		if err != nil {
			t.Fatal(err)
		}
		if out, err := start(); (err == nil) != writes {
			t.Fatal(writes, out, err)
		}
	}
}

func TestPolicyIsReadAgainBeforeRunning(t *testing.T) {
	b := open(t)
	p := b.file("a.txt", "old")
	args := map[string]any{"path": "a.txt", "content": "new"}
	pl := b.plan("s", "write_file", args, "ask")
	m := b.run("s", pl, func() map[string]any {
		os.MkdirAll(filepath.Join(b.home, ".ollacode"), 0o700)
		if err := os.WriteFile(filepath.Join(b.home, ".ollacode", "config.json"), []byte(`{"policies":{"ollama":{"write":false}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		return yes()
	})
	if !failed(m, codeTool) {
		t.Fatal(m)
	}
	b.want(p, "old")
	if d := b.plan("s", "write_file", args, "auto"); d["decision"] != "deny" || d["stage"] != "policy" || d["planId"] != nil {
		t.Fatal(d)
	}
}

func TestAlwaysAllowIsNarrow(t *testing.T) {
	b := open(t)
	one := map[string]any{"command": "echo 1"}
	m := b.run("s", b.plan("s", "run_shell", one, "ask"), func() map[string]any { return map[string]any{"allow": true, "always": true} })
	if m["error"] != nil {
		t.Fatal(m)
	}
	for _, c := range []struct {
		session, command, want string
	}{{"s", "echo 1", "allow"}, {"s", "echo 1 ", "ask"}, {"s", "echo 2", "ask"}, {"other", "echo 1", "ask"}} {
		if d := b.plan(c.session, "run_shell", map[string]any{"command": c.command}, "ask"); d["decision"] != c.want {
			t.Fatal(c, d)
		}
	}
}

func TestExternalCannotStandInForCoreTools(t *testing.T) {
	b := open(t)
	b.send(map[string]any{"id": 5, "method": "tool.plan", "params": map[string]any{"sessionId": "s", "runId": "r", "cwd": b.cwd, "tool": "external",
		"args": map[string]any{"name": "run_shell", "label": "x", "readOnly": true}}})
	if m := b.next(); !failed(m, codeParams) {
		t.Fatal(m)
	}
}

func TestWriteWithoutContentIsRefused(t *testing.T) {
	b := open(t)
	p := b.file("a.txt", "old")
	for _, mode := range []string{"auto", "acceptEdits"} {
		for _, args := range []map[string]any{{"path": "a.txt"}, {"path": "a.txt", "content": nil}} {
			b.n++
			b.send(map[string]any{"id": b.n, "method": "tool.plan", "params": map[string]any{"sessionId": "s", "runId": "r", "cwd": b.cwd, "tool": "write_file", "args": args, "mode": mode}})
			if m := b.next(); !failed(m, codeParams) {
				t.Fatal(mode, args, m)
			}
		}
	}
	b.want(p, "old")
}

func TestResetEndsAnOpenQuestion(t *testing.T) {
	b := open(t)
	p := b.file("a.txt", "old")
	args := map[string]any{"path": "a.txt", "content": "new"}
	m := b.run("s", b.plan("s", "write_file", args, "ask"), func() map[string]any {
		b.send(map[string]any{"id": "x", "method": "session.reset", "params": map[string]any{"sessionId": "s"}})
		for {
			m := b.next()
			if m["id"] == "x" {
				return map[string]any{"allow": true, "always": true}
			}
			b.kept = append(b.kept, m)
		}
	})
	if !failed(m, codeCancelled) {
		t.Fatal(m)
	}
	b.want(p, "old")
	if d := b.plan("s", "write_file", args, "ask"); d["decision"] != "ask" {
		t.Fatal(d)
	}
}
