package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/team"
)

func TestDiffCommand(t *testing.T) {
	dir := t.TempDir()
	home := config.Home(t.TempDir())
	m := &chat{ctx: t.Context(), media: &media{home: home, dir: dir}}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	write := func(file, body string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	show := func(input string) string {
		t.Helper()
		cmd, err := m.dispatch(input)
		if err != nil {
			t.Fatal(err)
		}
		m.Update(cmd())
		text := strings.Join(m.pageLines(), "\n")
		m.pageKey("esc")
		return text
	}
	if !strings.Contains(show("/diff"), "비교 실패") {
		t.Fatal("missing Git error")
	}
	git("init", "-q")
	git("config", "core.autocrlf", "false")
	if got := show("/diff"); got != "변경 없음" {
		t.Fatal(got)
	}
	file := "한 글[1].txt"
	path := filepath.Join(dir, file)
	write(path, "index\n")
	git("add", "--", file)
	write(path, "work\x1b[31m\n")
	write(filepath.Join(dir, "한 글1.txt"), "private")
	t.Setenv("GIT_DIR", t.TempDir())
	if got := show("/diff --staged\t" + file); !strings.Contains(got, "+index") || strings.Contains(got, "work") || strings.Contains(got, "미추적") {
		t.Fatal(got)
	}
	if got := show("/diff " + file); !strings.Contains(got, "+work") || strings.ContainsAny(got, "\x1b") || strings.Contains(got, "미추적") {
		t.Fatal(got)
	}
	if got := show("/diff"); !strings.Contains(got, "미추적 파일\n한 글1.txt") || strings.Contains(got, "private") {
		t.Fatal(got)
	}
	if got := show("/diff --stat"); got != "변경 없음" {
		t.Fatal(got)
	}
	if _, err := m.dispatch("/diff ../outside"); err == nil {
		t.Fatal("outside")
	}
	cmd, err := m.dispatch("/diff")
	if err != nil {
		t.Fatal(err)
	}
	m.pageKey("esc")
	m.Update(cmd())
	if m.panel != nil {
		t.Fatal("cancelled panel reopened")
	}
	m.media.dir = filepath.Join(dir, "sub")
	if err := os.Mkdir(m.media.dir, 0700); err != nil {
		t.Fatal(err)
	}
	if got := show("/diff"); got != "변경 없음" {
		t.Fatal("parent changes visible", got)
	}
	if err := os.MkdirAll(filepath.Dir(home.UserConfig()), 0700); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{`"read":false`, `"sandboxFiles":[]`} {
		write(home.UserConfig(), `{"policies":{"ollama":{`+rule+`}}}`)
		if _, err := m.dispatch("/diff"); err == nil {
			t.Fatal(rule)
		}
	}
}

func TestDiffView(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	line := "+한글   /a/b/c/d/e/f/g"
	m := &chat{width: 10, panel: &page{diff: &diffView{}, lines: []string{line}}}
	if got := strings.Join(m.pageLines(), ""); got != line {
		t.Fatal(got)
	}
	m.width = 80
	if len(m.pageLines()) != 1 || !strings.Contains(m.pageView().Content, "\x1b[32m"+line) {
		t.Fatal(m.pageView().Content)
	}
	t.Setenv("NO_COLOR", "1")
	if strings.Contains(m.pageView().Content, "\x1b") {
		t.Fatal("unexpected color")
	}
}

const twoHunkHeader = "diff --git a/a b/a\n--- a/a\n+++ b/a\n"
const firstHunk = "@@ -1 +1 @@\n-old\n+new\n"
const secondHunk = "@@ -20 +20 @@\n-before\n+after\n"
const otherPatch = "diff --git a/b b/b\nnew file mode 100644\n--- /dev/null\n+++ b/b\n@@ -0,0 +1 @@\n+한글"

func TestDiffNavigation(t *testing.T) {
	if files := patchFiles("warning\n" + twoHunkHeader + firstHunk + otherPatch); len(files) != 2 || !strings.HasPrefix(files[0], "warning\n") {
		t.Fatal(files)
	}
	m := &chat{rows: 2, width: 24, panel: &page{diff: &diffView{cancel: func() {}}}}
	files := patchFiles(twoHunkHeader + firstHunk + secondHunk + otherPatch)
	m.Update(diffResult{m.panel, "작업 폴더", files})
	for _, tc := range []struct {
		k    string
		want string
	}{{"n", "@@ -1 "}, {"n", "@@ -20 "}, {"p", "@@ -1 "}, {"tab", "파일 2/2"}, {"tab", "파일 1/2"}, {"shift+tab", "파일 2/2"}} {
		m.pageKey(tc.k)
		if view := m.pageView().Content; !strings.Contains(view, tc.want) {
			t.Fatalf("%s: %s", tc.k, view)
		}
	}
	if m.panel.top != 0 || !strings.HasPrefix(m.panel.lines[0], "diff --git a/b") {
		t.Fatal(m.panel)
	}
	m.pageKey("shift+tab")
	m.width = 12
	m.pageKey("n")
	if !strings.HasPrefix(m.pageLines()[m.panel.top], "@@ -1 ") {
		t.Fatal("wrapped header")
	}
}

func TestTeamPatchSelection(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := &chat{ctx: ctx, task: cancel}
	patch := twoHunkHeader + firstHunk + secondHunk + otherPatch
	keys := []tea.KeyPressMsg{{Code: 'h', Text: "h"}, {Code: 'n', Mod: tea.ModCtrl}, {Code: 'y', Mod: tea.ModCtrl}, {Code: 'y', Mod: tea.ModCtrl}}
	m.send = func(msg tea.Msg) {
		v := msg.(nativeApproval)
		if len(keys) == 0 || v.canSplit != (len(keys) == 4) {
			t.Fatal("unexpected prompt", v.title)
		}
		if len(keys) == 2 && v.body != twoHunkHeader+secondHunk {
			t.Fatal("header lost")
		}
		m.Update(msg)
		m.Update(keys[0])
		keys = keys[1:]
	}
	got := m.pickPatch(ctx, patch)
	if len(keys) != 0 || got != twoHunkHeader+secondHunk+otherPatch || !team.ApprovedSubset(patch, got) {
		t.Fatal(got)
	}
	m.send = func(msg tea.Msg) {
		m.Update(msg)
		if msg.(nativeApproval).canSplit {
			m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
		} else {
			m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		}
	}
	if m.pickPatch(ctx, patch) != "" || ctx.Err() == nil {
		t.Fatal("cancellation retained a selection")
	}
}

func TestGitApplyChosenHunk(t *testing.T) {
	dir := t.TempDir()
	git := func(input string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "core.autocrlf=false"}, args...)...)
		cmd.Dir = dir
		for _, e := range os.Environ() {
			if !strings.HasPrefix(strings.ToUpper(e), "GIT_") {
				cmd.Env = append(cmd.Env, e)
			}
		}
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	git("", "init", "-q")
	file := filepath.Join(dir, "sample.txt")
	write := func(body string) {
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	gap := strings.Repeat("same\n", 20)
	base := "one\n" + gap + "two\n"
	write(base)
	git("", "add", "--", "sample.txt")
	write("first\n" + gap + "second\n")
	patch := git("", "diff", "--no-color", "--no-ext-diff", "--no-textconv")
	write(base)
	m := &chat{send: func(msg tea.Msg) {
		v := msg.(nativeApproval)
		switch {
		case v.canSplit:
			v.answer <- pickHunks
		case strings.Contains(v.body, "+second"):
			v.answer <- approve
		default:
			v.answer <- reject
		}
	}}
	selected := m.pickPatch(t.Context(), patch)
	if !team.ApprovedSubset(patch, selected) {
		t.Fatal("invalid selection", selected)
	}
	git(selected, "apply", "--check", "-")
	git(selected, "apply", "-")
	if got, err := os.ReadFile(file); err != nil || string(got) != "one\n"+gap+"second\n" {
		t.Fatal(err, string(got))
	}
}
