package service

import (
	"context"
	"errors"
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

func initProject(t *testing.T, s Server) {
	t.Helper()
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, string(s.Home))
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, name := range []string{"GIT_WORK_TREE", "GIT_DIR", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_CONFIG_GLOBAL"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = s.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
}

func TestServiceTeam(t *testing.T) {
	s := testServer(t)
	initProject(t, s)
	id := serviceCmd(t, s, "submit a | b | c")
	serviceCmd(t, s, "send "+id+" followup")
	dir, _ := s.storage()
	file := filepath.Join(dir, id+".json")
	j, err := readTask(file)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate interruption before dispatch. The same ID must be used once.
	_ = j.Set("state", "진행")
	if err := saveTask(file, j); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	s.Run = func(ctx context.Context, name string, req provider.Request) (provider.Result, error) {
		calls.Add(1)
		snapshot, err := readTask(file)
		if err != nil {
			return provider.Result{}, err
		}
		if snapshot.Get("team").Text() != filepath.Base(filepath.Dir(req.Dir)) || !snapshot.Get("recovered").Truthy() {
			t.Error("team assignment not durable")
		}
		if !strings.Contains(req.Prompt, "followup") || config.MeterFrom(ctx) == nil {
			t.Error("missing message or tracking")
		}
		if req.Access == provider.Read {
			if name != "codex" || filepath.Base(req.Dir) != "merged" {
				t.Error("expected integrated review")
			}
			_, err := s.Command(ctx, "stop")
			return provider.Result{Text: "TEAM_APPROVED"}, err
		}
		if req.Access != provider.Edit {
			t.Error("unexpected access")
		}
		if name == "claude" {
			return provider.Result{}, errors.New("offline")
		}
		label := filepath.Base(req.Dir)
		if label == "claude" && name != "codex" {
			t.Error("wrong fallback")
		}
		err = os.WriteFile(filepath.Join(req.Dir, label+".txt"), []byte(label+"\n"), 0600)
		return provider.Result{Text: "TEAM_OK"}, err
	}
	// The recovery, reassignment and review all share this Git integration deadline.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	if err := s.Serve(ctx); err != nil {
		t.Fatal(err)
	}
	got := serviceCmd(t, s, "show "+id)
	if !strings.HasPrefix(got, "검토 완료\n") || !strings.Contains(got, "1회 재배정") || calls.Load() != 5 {
		t.Fatal(calls.Load(), got)
	}
	for _, role := range reviewRoles {
		if _, err := os.Stat(filepath.Join(s.Dir, role.name+".txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("applied patch to user project")
		}
	}
	if err := s.Serve(ctx); err != nil || calls.Load() != 5 {
		t.Fatal("repeated work", err)
	}
}

func TestServiceCancelDuringEdit(t *testing.T) {
	s := testServer(t)
	initProject(t, s)
	id := serviceCmd(t, s, "submit a | b | c")
	var calls atomic.Int32
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	s.Run = func(ctx context.Context, name string, req provider.Request) (provider.Result, error) {
		if calls.Add(1) == 1 {
			if got, err := s.Command(ctx, "send "+id+" update"); err != nil || !strings.Contains(got, "우편함") {
				t.Error(got, err)
			}
			if _, err := s.Command(ctx, "cancel "+id); err != nil {
				t.Error(err)
			}
		}
		<-ctx.Done()
		return provider.Result{}, ctx.Err()
	}
	if err := s.Serve(ctx); err != nil {
		t.Fatal(err)
	}
	got := serviceCmd(t, s, "show "+id)
	if !strings.HasPrefix(got, "취소\n") || strings.Contains(got, "재배정") || calls.Load() < 1 || calls.Load() > 3 {
		t.Fatal(got, calls.Load())
	}
}

func TestServiceJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	s := testServer(t)
	js := func(input string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", `
 import os from 'node:os';
 import {service,serve} from './src/service.js';
 const [root,input,home]=process.argv.slice(1);
 if(os.homedir()!==home) throw Error('home');
 if(input==='serve'){
  await serve(root,{},async(cwd,task,opt)=>{
   if(task!=='start a | b | c'||opt.messages().trim()!=='more')throw Error('unexpected input');
   opt.report('fixture');await service(root,'stop');
  },3000);
 }else process.stdout.write(await service(root,input));
 `, s.Dir, input, string(s.Home))
		cmd.Dir = filepath.Join("..", "..")
		cmd.Env = append(cmd.Environ(), "HOME="+string(s.Home), "USERPROFILE="+string(s.Home), "NODE_OPTIONS=")
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(input, err, string(b))
		}
		return string(b)
	}
	goID := serviceCmd(t, s, "submit a | b | c")
	serviceCmd(t, s, "send "+goID+" more")
	js("serve")
	if got := serviceCmd(t, s, "show "+goID); got != "검토 완료\na | b | c\nfixture" {
		t.Fatal(got)
	}
	jsID := js("submit one | two | three")
	js("cancel " + jsID)
	if err := s.Serve(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"status", "show " + goID, "show " + jsID} {
		if got, want := serviceCmd(t, s, input), js(input); got != want {
			t.Fatal(input, got, want)
		}
	}
}

func TestServiceCrash(t *testing.T) {
	if home := os.Getenv("OLLACODE_TEST_SERVER_HOME"); home != "" {
		s := Server{Home: config.Home(home), Dir: os.Getenv("OLLACODE_TEST_SERVER_DIR")}
		s.Run = func(ctx context.Context, _ string, _ provider.Request) (provider.Result, error) {
			<-ctx.Done()
			return provider.Result{}, ctx.Err()
		}
		t.Fatal(s.Serve(t.Context()))
	}
	s := testServer(t)
	initProject(t, s)
	id := serviceCmd(t, s, "submit one | two | three")
	dir, _ := s.storage()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestServiceCrash$")
	cmd.Env = append(cmd.Environ(), "OLLACODE_TEST_SERVER_HOME="+string(s.Home), "OLLACODE_TEST_SERVER_DIR="+s.Dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	for {
		j, err := readTask(filepath.Join(dir, id+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if len(j.Get("lines").Items()) >= 4 {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("worker did not dispatch")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := s.Serve(ctx); err == nil || err.Error() != "이미 실행 중" {
		t.Fatal("second worker", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if cmd.Wait() == nil {
		t.Fatal("worker did not crash")
	}
	if status := serviceCmd(t, s, "status"); !strings.Contains(status, "중단") {
		t.Fatal(status)
	}
	// Move only this fixture's PID timestamp past the two second startup window.
	past := time.Now().Add(-3 * time.Second)
	if err := os.Chtimes(filepath.Join(dir, "pid"), past, past); err != nil {
		t.Fatal(err)
	}
	if err := s.Serve(ctx); err != nil {
		t.Fatal(err)
	}
	if got := serviceCmd(t, s, "show "+id); !strings.HasPrefix(got, "실패\n") || !strings.Contains(got, "작업 보존 · /team show ") {
		t.Fatal(got)
	}
}
