package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/service"
)

// Reuse the test binary as both the short-lived CLI and its detached worker.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && (os.Args[1] == "queue" || os.Args[1] == "queue-worker" || os.Args[1] == "service" || os.Args[1] == "service-worker" || os.Args[1] == "update") {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestUpdatePreview(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".ollacode", "updates")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "manifest.json")
	if err := os.WriteFile(file, []byte(`{"version":"2.0.9"}`), 0600); err != nil {
		t.Fatal(err)
	}
	state := fmt.Sprintf(`{"channel":{"file":%q},"checked":123}`, file)
	if err := os.WriteFile(filepath.Join(root, "state.json"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "update", "check", "--base-version", "2.0.10")
	cmd.Dir = home
	cmd.Env = append(cmd.Environ(), "HOME="+home, "USERPROFILE="+home, "PATH="+home)
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "최신 상태" {
		t.Fatal(string(out), err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "state.json")); err != nil || string(got) != state {
		t.Fatal("state changed", err)
	}
	if err := run([]string{"update", "install"}); err != errUsage {
		t.Fatal(err)
	}
}

func TestServiceLifecycle(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cli := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, exe, append([]string{"service"}, args...)...)
		cmd.Dir = root
		cmd.Env = append(cmd.Environ(), "HOME="+home, "USERPROFILE="+home, "APPDATA="+home, "PATH="+home, "OLLACODE_CLI_ISOLATION=native")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	if err := run([]string{"service-login", root, "wrong key"}); err == nil {
		t.Fatal("wrong project key accepted")
	}
	if !strings.Contains(cli("autostart", "on"), " ON ") || !strings.Contains(cli("autostart", "off"), " OFF ") {
		t.Fatal("autostart")
	}
	id := cli("submit", "a | b | c")
	cli("cancel", id)
	s := service.Server{Home: config.Home(home), Dir: root}
	defer s.Command(context.Background(), "stop")
	started := cli("start")
	pid, ok := strings.CutPrefix(started, "서버 시작 ")
	if !ok || pid == "" || cli("start") != "이미 실행 중 "+pid {
		t.Fatal(started)
	}
	for !strings.HasPrefix(cli("show", id), "취소\n") {
		if ctx.Err() != nil {
			t.Fatal("task was not cancelled")
		}
		time.Sleep(25 * time.Millisecond)
	}
	cli("stop")
	for !strings.HasPrefix(cli("status"), "서버 꺼짐") {
		if ctx.Err() != nil {
			t.Fatal("service did not stop")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestDetachedOffline(t *testing.T) {
	home, dir, empty := t.TempDir(), t.TempDir(), t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "queue", "add", "offline")
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "HOME="+home, "USERPROFILE="+home, "PATH="+empty, "OLLACODE_CLI_ISOLATION=native")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	id := strings.TrimSpace(string(out))
	q := service.Queue{Home: config.Home(home), Dir: dir}
	for {
		got, err := q.Command("list")
		if err != nil {
			t.Fatal(err)
		}
		if got == id+" · 실패 · 0/3" {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(id, got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, err := q.Command("show " + id)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"claude", "codex", "antigravity"} {
		if !strings.Contains(got, p+" · ") {
			t.Fatal(got)
		}
	}
	entries, err := os.ReadDir(filepath.Join(home, ".ollacode", "usage"))
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}
