package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/provider"
)

func TestQueueJavaScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node required for comparison with src/queue.js")
	}
	q := testQueue(t)
	// Work in a temporary project. Never start the real JS CLI or a provider.
	js := func(input string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", `
 import {queue,work} from './src/queue.js';
 import {budget} from './src/usage.js';
 import os from 'node:os';
 const [cwd,input,home]=process.argv.slice(1);
 if(os.homedir()!==home) throw Error('unexpected test home');
 budget(3000);
 const answer=input.startsWith('work ')?
 await work(cwd,input.slice(5),async p=>{if(p==='codex')throw Error('offline');return {text:p+' report'}}):
 await queue(cwd,input,{models:{codex:{model:'demo',effort:'high'}},launch:async()=>{}});
 process.stdout.write(answer);
 `, q.Dir, input, string(q.Home))
		cmd.Dir = filepath.Join("..", "..")
		cmd.Env = append(cmd.Environ(), "HOME="+string(q.Home), "USERPROFILE="+string(q.Home), "NODE_OPTIONS=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("JS %s: %v %s", input, err, out)
		}
		return string(out)
	}
	id := js("add 교차 검사")
	if !jobID.MatchString(id) {
		t.Fatal(id)
	}
	q.Run = func(ctx context.Context, p string, r provider.Request) (provider.Result, error) {
		if p != "codex" || r.Model != "demo" || r.Effort != "high" {
			t.Error(p, r)
		}
		return provider.Result{Text: "recovered"}, nil
	}
	if js("work "+id) != "실패" {
		t.Fatal("expected JS partial result")
	}
	command(t, q, "resume "+id)
	if got, err := q.Work(t.Context(), id); got != "완료" || err != nil {
		t.Fatal(got, err)
	}
	other := command(t, q, "add Go to JS")
	if js("work "+other) != "실패" {
		t.Fatal("JS did not run Go record")
	}
	jsStop := command(t, q, "add stop")
	goStop := command(t, q, "add stop")
	for _, key := range []string{jsStop, goStop} {
		command(t, q, "cancel "+key)
	}
	if js("work "+jsStop) != "취소" {
		t.Fatal("JS cancellation failed")
	}
	if state, err := q.Work(t.Context(), goStop); err != nil || state != "취소" {
		t.Fatal(state, err)
	}
	if got, want := command(t, q, "show "+goStop), js("show "+jsStop); got != want {
		t.Fatalf("cancel: Go %q JS %q", got, want)
	}
	for _, input := range []string{"list", "show " + id, "show " + other} {
		if got, want := command(t, q, input), js(input); got != want {
			t.Fatalf("%s: Go %q JS %q", input, got, want)
		}
	}
}

func TestQueueConcurrentClaimAndCancel(t *testing.T) {
	q := testQueue(t)
	id := command(t, q, "add concurrent")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var calls atomic.Int32
	ready := make(chan struct{}, 6)
	q.Run = func(ctx context.Context, p string, r provider.Request) (provider.Result, error) {
		calls.Add(1)
		ready <- struct{}{}
		if p == "codex" {
			return provider.Result{Text: "preserved"}, nil
		}
		<-ctx.Done()
		return provider.Result{}, ctx.Err()
	}
	done := make(chan string, 2)
	for range 2 {
		go func() {
			state, err := q.Work(ctx, id)
			if err != nil {
				done <- err.Error()
			} else {
				done <- state
			}
		}()
	}
	for range 3 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("missing parallel calls")
		}
	}
	select {
	case s := <-done:
		if s != "대기 중인 작업이 아닙니다." {
			t.Fatal(s)
		}
	case <-ctx.Done():
		t.Fatal("duplicate worker not rejected")
	}
	for !strings.Contains(command(t, q, "show "+id), "preserved") {
		if ctx.Err() != nil {
			t.Fatal("partial result not persisted")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := command(t, q, "cancel "+id); got != id+" · 진행" {
		t.Fatal(got)
	}
	if state := <-done; state != "취소" || ctx.Err() != nil || calls.Load() != 3 {
		t.Fatal(state, calls.Load(), ctx.Err())
	}
	if got := command(t, q, "list"); got != id+" · 취소 · 1/3" {
		t.Fatal(got)
	}
	var launched atomic.Int32
	q.Launch = func(dir, id string) error { launched.Add(1); return nil }
	resumed := make(chan error, 8)
	for range 8 {
		go func() { _, err := q.Command("resume " + id); resumed <- err }()
	}
	var successes int
	for range 8 {
		if <-resumed == nil {
			successes++
		}
	}
	if successes != 1 || launched.Load() != 1 {
		t.Fatal(successes, launched.Load())
	}
}

func TestQueueWorkerCrash(t *testing.T) {
	if id := os.Getenv("OLLACODE_TEST_CRASH_QUEUE_ID"); id != "" {
		q := Queue{Home: config.Home(os.Getenv("OLLACODE_TEST_QUEUE_HOME")), Dir: os.Getenv("OLLACODE_TEST_QUEUE_DIR")}
		q.Run = func(ctx context.Context, p string, r provider.Request) (provider.Result, error) {
			if p == "claude" {
				return provider.Result{Text: "first"}, nil
			}
			<-ctx.Done()
			return provider.Result{}, ctx.Err()
		}
		_, err := q.Work(t.Context(), id)
		t.Fatal("expected parent to terminate worker", err)
	}
	q := testQueue(t)
	id := command(t, q, "add after crash")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestQueueWorkerCrash$")
	cmd.Env = append(cmd.Environ(), "OLLACODE_TEST_CRASH_QUEUE_ID="+id, "OLLACODE_TEST_QUEUE_HOME="+string(q.Home), "OLLACODE_TEST_QUEUE_DIR="+q.Dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	for command(t, q, "list") != id+" · 진행 · 1/3" {
		if ctx.Err() != nil {
			t.Fatal("no partial report")
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if cmd.Wait() == nil {
		t.Fatal("expected terminated process")
	}
	if got := command(t, q, "list"); got != id+" · 중단 · 1/3" {
		t.Fatal(got)
	}
	command(t, q, "resume "+id)
	var calls atomic.Int32
	q.Run = func(ctx context.Context, p string, r provider.Request) (provider.Result, error) {
		if p == "claude" {
			t.Error("repeated finished worker")
		}
		calls.Add(1)
		return provider.Result{Text: "next"}, nil
	}
	if state, err := q.Work(ctx, id); err != nil || state != "완료" || calls.Load() != 2 {
		t.Fatal(state, err, calls.Load())
	}
}

func TestQueueStaleLaunch(t *testing.T) {
	q := testQueue(t)
	id := command(t, q, "add lock")
	command(t, q, "cancel "+id)
	if got, err := q.Work(t.Context(), id); got != "취소" || err != nil {
		t.Fatal(got, err)
	}
	lock := jobPath(t, q, id) + ".launch"
	old := time.Now().Add(-time.Minute)
	for _, tc := range []struct {
		pid   int
		when  time.Time
		allow bool
	}{
		{os.Getpid(), old, false}, {-1, time.Now(), false}, {-1, old, true},
	} {
		if err := os.WriteFile(lock, []byte(fmt.Sprint(tc.pid)), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(lock, tc.when, tc.when); err != nil {
			t.Fatal(err)
		}
		_, err := q.Command("resume " + id)
		if (err == nil) != tc.allow {
			t.Fatal(tc, err)
		}
	}
}
