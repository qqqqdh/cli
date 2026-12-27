package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/proc"
)

type diffView struct {
	cancel context.CancelFunc
	files  []string
	file   int
	width  int
	rows   []string
	hunks  []int
}

type diffResult struct {
	panel *page
	title string
	files []string
}

// Keep original delimiters and the final newline for team.ApprovedSubset.
func patchFiles(s string) []string {
	var files []string
	start := 0
	// Keep Git warnings before the first patch on the first page.
	if !strings.HasPrefix(s, "diff --git ") {
		if i := strings.Index(s, "\ndiff --git "); i >= 0 {
			start = i + 1
		}
	}
	for {
		i := strings.Index(s[start:], "\ndiff --git ")
		if i < 0 {
			return append(files, s)
		}
		i += start
		start = 0
		files = append(files, s[:i+1])
		s = s[i+1:]
	}
}

func (p *page) selectDiff(i int) {
	d := p.diff
	d.file = (i + len(d.files)) % len(d.files)
	d.width, p.top = 0, 0
	p.lines = strings.Split(strings.TrimSuffix(d.files[d.file], "\n"), "\n")
}

func diffCommand(m *chat, _, arg string) (tea.Cmd, error) {
	if m.current != nil || m.media == nil {
		return nil, errors.New("대기 상태에서 Git 변경을 확인하세요.")
	}
	policy, err := m.media.home.Policy("ollama")
	if err != nil {
		return nil, err
	}
	if policy.Denied("read") || policy.HasSandbox {
		return nil, errors.New("파일 읽기 정책으로 Git 비교가 제한됩니다.")
	}
	title := "작업 폴더"
	flag := arg
	if i := strings.IndexFunc(arg, jscompat.IsSpace); i >= 0 {
		flag = arg[:i]
	}
	staged := flag == "--staged"
	if staged {
		arg = jscompat.Trim(arg[len(flag):])
		title = "스테이징"
	}
	if arg != "" && !filepath.IsLocal(arg) {
		return nil, errors.New("프로젝트 안의 상대 경로를 입력하세요.")
	}
	// An empty pathspec would include changes above the project directory.
	arg = filepath.Clean(arg)
	ctx, cancel := context.WithCancel(m.ctx)
	p := &page{title: "Git 변경 확인 중 · Esc 취소", diff: &diffView{cancel: cancel}}
	m.panel = p
	dir := m.media.dir
	return func() tea.Msg {
		defer cancel()
		body, err := gitDiff(ctx, dir, arg, staged)
		if err != nil {
			body = "Git 비교 실패 · " + err.Error()
		}
		return diffResult{p, title, patchFiles(strings.ReplaceAll(clean(body), "\t", "    "))}
	}, nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "GIT_") {
			env = append(env, e)
		}
	}
	opts := []string{"--literal-pathspecs", "-c", "core.quotePath=false", "-c", "core.fsmonitor=false", "--no-pager"}
	r, err := proc.Run(ctx, proc.Spec{Name: "git", Dir: dir, Env: env, Args: append(opts, args...), Timeout: 20 * time.Second, Limit: 8 << 20})
	if err != nil {
		return "", err
	}
	if r.Reason != "" {
		return "", fmt.Errorf("git %s · %s", args[0], r.Reason)
	}
	if r.Truncated {
		return "", errors.New("Git 출력이 8 MiB를 넘었습니다. 파일을 지정하세요.")
	}
	if r.Code != 0 {
		return "", fmt.Errorf("git %s (%d) · %s", args[0], r.Code, jscompat.OneLine(string(r.Output), 240))
	}
	return strings.TrimSuffix(string(r.Output), "\n"), nil
}
func gitDiff(ctx context.Context, dir, file string, staged bool) (string, error) {
	git := func(args ...string) (string, error) {
		return runGit(ctx, dir, append(args, "--", file)...)
	}
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv"}
	if staged {
		args = append(args, "--cached")
	}
	body, err := git(args...)
	if err != nil {
		return "", err
	}
	if body == "" {
		body = "변경 없음"
	}
	if !staged {
		files, err := git("ls-files", "--others", "--exclude-standard")
		if err != nil {
			return "", err
		}
		if files != "" {
			body += "\n미추적 파일\n" + files
		}
	}
	return body, nil
}
