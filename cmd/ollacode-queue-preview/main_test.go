package main

import (
	"context"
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
	if len(os.Args) > 1 && (os.Args[1] == "queue" || os.Args[1] == "queue-worker") {
		main()
		return
	}
	os.Exit(m.Run())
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
