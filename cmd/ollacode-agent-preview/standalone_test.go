package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/team"
)

func TestStandaloneCommands(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	ctx := t.Context()
	call := func(exit int, match string, args ...string) string {
		t.Helper()
		var out, diag strings.Builder
		code := run(ctx, home, dir, "", args, &out, &diag)
		if code != exit || !strings.Contains(out.String()+diag.String(), match) {
			t.Fatalf("%v: %d %s %s", args, code, out.String(), diag.String())
		}
		return strings.TrimSpace(out.String())
	}
	call(0, version, "--version")
	call(0, version, "-v")
	call(0, "project-check", "--help")
	call(0, "꺼짐", "update", "status")
	call(0, "꺼짐", "update")
	call(0, "duo-mcp", "collab")
	call(0, "무시", "trust")
	call(0, "허용", "trust", "allow")
	call(0, "무시", "trust", "revoke")
	call(1, "", "trust", "invalid")
	call(0, "총", "skills", "missing")
	call(0, "", "queue")
	call(0, "", "service", "status")
	call(1, "", "mail", "../", "all", "text")
	store, e := home.Storage(dir, "teams")
	if e != nil {
		t.Fatal(e)
	}
	id := "abcd1234-123"
	put(t, filepath.Join(store, id, "state.json"), `{"status":"작업 중"}`)
	call(0, "", "mail", id, "claude", "안녕", "팀")
	if _, e = team.Snapshot(ctx, home, dir, id); e != nil {
		t.Fatal(e)
	}
	call(1, "", "isolate", "../test.js")
	call(1, "", "diff", "../")
	call(1, "", "update", "check", "--base-version", "2.0.22")
	manifest := filepath.Join(dir, "manifest.json")
	put(t, manifest, `{"version":"2.0.22"}`)
	state, _ := json.Marshal(map[string]any{"channel": map[string]string{"file": manifest}})
	put(t, filepath.Join(home.Dir(), "updates", "state.json"), string(state))
	call(0, "manifest.json", "update", "status")
	call(0, "최신 상태", "update", "check", "--base-version", "2.0.22")
	call(1, "", "unknown")
	if _, e = runGit(ctx, dir, "init", "-q"); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(dir, "한 글.txt")
	put(t, file, "before\n")
	call(0, "한 글.txt", "diff")
	if _, e = runGit(ctx, dir, "add", "--", "한 글.txt"); e != nil {
		t.Fatal(e)
	}
	call(0, "+before", "diff", "--staged", "한 글.txt")
	saved := call(0, "", "checkpoint", "save")
	if !snapshotID.MatchString(saved) {
		t.Fatal(saved)
	}
	call(0, saved, "checkpoint", "list")
	put(t, file, "after\n")
	recovered := call(0, "", "checkpoint", "restore", saved)
	for path, want := range map[string]string{file: "after\n", filepath.Join(recovered, "한 글.txt"): "before\n"} {
		data, e := os.ReadFile(path)
		if e != nil || string(data) != want {
			t.Fatal(path, e)
		}
	}
	call(0, "MCP", "mcp", "--help")
	call(0, "", "mcp", "presets")
	call(1, "신뢰", "mcp", "add", "sample", "-s", "project", "--", "cmd")
	call(0, "", "mcp", "add", "sample", "--", "example", "한 글", "--flag")
	settings, err := home.Load(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(settings.Config.Get("mcpServers").Get("sample").Get("args").Bytes()); got != `["한 글","--flag"]` {
		t.Fatal(got)
	}
	call(0, "sample", "mcp", "ls")
	call(0, "example", "mcp", "get", "sample")
	call(0, "sample", "mcp", "disable", "sample")
	call(0, "비활성 true", "mcp", "get", "sample")
	call(0, "sample", "mcp", "enable", "sample")
	call(0, "sample", "mcp", "essential", "sample")
	call(0, "필수 true", "mcp", "get", "sample")
	call(0, "sample", "mcp", "rm", "sample")
	call(1, "", "mcp", "get", "sample")
	put(t, filepath.Join(string(home), ".claude.json"), `{"mcpServers":{"one":{"command":"fake"},"two":{"command":"skip"}}}`)
	call(0, "1개", "mcp", "import", "claude", "one")
	call(0, "비활성 true", "mcp", "get", "one")
	call(1, "", "mcp", "get", "two")
	put(t, home.UserConfig(), `{"policies":{"ollama":{"read":false,"write":false}}}`)
	for _, cmd := range []string{"project-check", "diff", "checkpoint", "mcp", "skills", "mail", "study"} {
		call(1, "", cmd)
	}
}

func TestStandaloneOffline(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	for _, file := range []string{"dir/one.GO", "dir/two.go", "node_modules/a.js", ".hidden/private", ".ollacode/config.json"} {
		put(t, filepath.Join(dir, file), "x")
	}
	report, err := inspectProject(ctx, dir, 150000)
	if err != nil || !strings.Contains(report, `"directories":2`) || !strings.Contains(report, `"files":3`) || !strings.Contains(report, `"go":2`) {
		t.Fatal(report, err)
	}
	if report, err = inspectProject(ctx, dir, 1); err != errTruncated || !strings.Contains(report, `"truncated":true`) {
		t.Fatal(report, err)
	}
	c, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = inspectProject(c, dir, 20); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err = study(ctx, dir, strings.NewReader("1\n\n"), io.Discard); err == nil {
		t.Fatal("incomplete")
	}
	input := "1\n\nwrong\ny5\n\nn3\n" + strings.Repeat("\ns1\n", 5)
	if _, err = study(ctx, dir, strings.NewReader(input), io.Discard); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "study-*.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	data, e := os.ReadFile(files[0])
	var saved struct {
		Terminal string
		Rows     []any
		Summary  struct{ Attempts, Success, Skipped, Ease int }
	}
	if e != nil || json.Unmarshal(data, &saved) != nil || len(saved.Rows) != 7 || saved.Terminal != "1" || saved.Summary.Attempts != 2 || saved.Summary.Success != 1 || saved.Summary.Skipped != 5 || saved.Summary.Ease != 4 {
		t.Fatal(string(data), e)
	}
}
