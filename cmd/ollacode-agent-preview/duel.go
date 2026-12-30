package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/proc"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/session"
)

// Preview-only command, kept out of builtins so the JS catalog parity holds.
// Runs two providers independently in isolated worktrees from the same commit
// and lets the user inspect and explicitly apply one result.
var duelCommand = command{"duel", "같은 기준 커밋에서 두 모델 독립 구현 비교 · /duel [--with a,b] [--verify 명령] 목표 | apply 모델 | status", true, runDuel}

const (
	duelUsage       = "사용법 · /duel [--with a,b] [--verify \"명령\"] 목표 | /duel apply 모델 | /duel status"
	duelVerifyLimit = 64 << 10
	duelVerifyTime  = 60 * time.Second
	duelAttemptTime = 5 * time.Minute
)

// Replaced in tests so isolation, comparison and apply run offline.
var (
	duelAsk = func(ctx context.Context, x *extensions, p, dir, prompt string) (string, error) {
		return x.request(ctx, p, dir, prompt, provider.Edit)
	}
	duelInstalled = func(p, dir string) bool { return crossInstalled(p, dir) }
	duelVerify    = duelRunVerify
)

var duelDepFiles = map[string]bool{
	"go.mod": true, "go.sum": true,
	"package.json": true, "package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true,
	"cargo.toml": true, "cargo.lock": true,
	"requirements.txt": true, "pyproject.toml": true, "poetry.lock": true,
}

type duelEntry struct {
	provider  string
	duration  time.Duration
	err       error
	patch     string
	files     []string
	deps      []string
	added     int
	deleted   int
	verifyRan bool
	verifyOK  bool
	verifyLog string
}

type duelRecord struct {
	base    string
	goal    string
	verify  string
	entries [2]duelEntry
}

type duelState struct {
	mu   sync.Mutex
	last *duelRecord
}

// Kept beside extensions so the shared struct does not change.
var duelStates sync.Map

func (x *extensions) duel() *duelState {
	v, _ := duelStates.LoadOrStore(x, &duelState{})
	return v.(*duelState)
}

// Serializes worktree registration/removal on shared Git metadata.
var duelGitMu sync.Mutex

func runDuel(m *chat, _ string, arg string) (tea.Cmd, error) {
	if m.ext == nil || m.media == nil {
		return nil, errors.New("대화 세션이 필요합니다.")
	}
	op, rest := splitArg(strings.TrimSpace(arg))
	switch op {
	case "status":
		if rest != "" {
			return nil, errors.New(duelUsage)
		}
		st := m.ext.duel()
		st.mu.Lock()
		rec := st.last
		st.mu.Unlock()
		if rec == nil {
			m.panel = &page{title: "/duel", lines: []string{"최근 비교 기록이 없습니다 · " + duelUsage}}
			return nil, nil
		}
		m.panel = &page{title: "/duel status", lines: strings.Split(duelReport(rec), "\n")}
		return nil, nil
	case "apply":
		name, extra := splitArg(rest)
		name = duelNormalizeProvider(name)
		if name == "" || extra != "" {
			return nil, errors.New("사용법 · /duel apply codex|claude|antigravity")
		}
		policy, err := m.media.home.Policy("ollama")
		if err != nil {
			return nil, err
		}
		if policy.Denied("write") || policy.HasSandbox {
			return nil, errors.New("사용자 정책으로 파일 쓰기가 차단돼 /duel apply 를 실행할 수 없습니다")
		}
		return m.work("duel-apply", func(ctx context.Context) (string, error) {
			return m.duelApply(ctx, m.media.dir, name)
		}), nil
	}

	pair, verifyCmd, goal, err := duelArgs(arg)
	if err != nil {
		return nil, err
	}
	dir := m.media.dir
	if pair == nil {
		for _, p := range trioNames {
			if len(pair) < 2 && duelInstalled(p, dir) {
				pair = append(pair, p)
			}
		}
		if len(pair) < 2 {
			return nil, errors.New("설치된 외부 CLI가 두 개 이상 필요합니다 · /doctor 로 확인하세요")
		}
	}
	policy, err := m.media.home.Policy("ollama")
	if err != nil {
		return nil, err
	}
	if policy.Denied("read") || policy.Denied("write") || policy.HasSandbox {
		return nil, errors.New("사용자 정책으로 Git 작업 공간 준비가 제한됩니다")
	}
	if verifyCmd != "" && policy.Denied("shell") {
		return nil, errors.New("사용자 정책으로 셸 검증 명령 실행이 차단됩니다")
	}
	for _, p := range pair {
		pp, err := m.media.home.Policy(p)
		if err != nil {
			return nil, err
		}
		if pp.Denied("model") || pp.Denied("network") || pp.HasSandbox {
			return nil, fmt.Errorf("사용자 정책으로 %s 전송이 차단됩니다", p)
		}
	}
	return m.work("duel", func(ctx context.Context) (string, error) {
		return m.runDuelWork(ctx, dir, pair, verifyCmd, goal)
	}), nil
}

func duelNormalizeProvider(s string) string {
	n := strings.ToLower(strings.TrimSpace(s))
	if n == "agy" {
		return "antigravity"
	}
	return n
}

func duelArgs(arg string) (pair []string, verifyCmd, goal string, err error) {
	rest := strings.TrimSpace(arg)
	for rest != "" {
		op, tail := splitArg(rest)
		switch op {
		case "--with":
			names, tail2 := splitArg(tail)
			pair = nil
			for _, n := range strings.Split(names, ",") {
				n = duelNormalizeProvider(n)
				if !slices.Contains(trioNames, n) {
					return nil, "", "", errors.New("--with 에는 codex, claude, antigravity 중 서로 다른 두 개를 쉼표로 지정하세요")
				}
				pair = append(pair, n)
			}
			if len(pair) != 2 || pair[0] == pair[1] {
				return nil, "", "", errors.New("--with 에는 서로 다른 두 제공자를 지정하세요 · 예: --with codex,claude")
			}
			rest = tail2
			continue
		case "--verify":
			tail = strings.TrimSpace(tail)
			if tail == "" {
				return nil, "", "", errors.New("--verify 뒤에 실행할 테스트 명령을 지정하세요")
			}
			if tail[0] == '"' || tail[0] == '\'' {
				q := tail[0]
				end := strings.IndexByte(tail[1:], q)
				if end < 0 {
					return nil, "", "", errors.New("--verify 따옴표가 닫히지 않았습니다")
				}
				verifyCmd = strings.TrimSpace(tail[1 : 1+end])
				rest = strings.TrimSpace(tail[2+end:])
			} else {
				verifyCmd, rest = splitArg(tail)
			}
			if verifyCmd == "" {
				return nil, "", "", errors.New("--verify 뒤에 실행할 테스트 명령을 지정하세요")
			}
			continue
		}
		if strings.HasPrefix(op, "--") {
			return nil, "", "", errors.New(duelUsage)
		}
		goal = rest
		break
	}
	if goal == "" {
		return nil, "", "", errors.New(duelUsage)
	}
	return pair, verifyCmd, goal, nil
}

func duelCleanBase(ctx context.Context, dir string) (string, error) {
	head, err := runGit(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", errors.New("커밋이 있는 Git 저장소 루트에서만 /duel 을 실행할 수 있습니다")
	}
	prefix, err := runGit(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	status, err := runGit(ctx, dir, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(prefix) != "" || strings.TrimSpace(status) != "" {
		return "", errors.New("깨끗한 Git 저장소 루트가 필요합니다 · 현재 변경을 먼저 커밋하거나 정리하세요")
	}
	return strings.TrimSpace(head), nil
}

func (m *chat) runDuelWork(ctx context.Context, dir string, pair []string, verifyCmd, goal string) (string, error) {
	base, err := duelCleanBase(ctx, dir)
	if err != nil {
		return "", err
	}
	shortBase := base
	if len(shortBase) > 12 {
		shortBase = shortBase[:12]
	}
	verifyNote := "미지정"
	if verifyCmd != "" {
		verifyNote = verifyCmd
	}
	confirmBody := fmt.Sprintf("기준 커밋 · %s\n비교 모델 · %s, %s\n검증 명령 · %s\n목표 · %s\n\n각 모델은 임시 격리 작업 공간(git worktree)에서 독립 구현하며, 원본 작업 폴더는 /duel apply 승인 전까지 변경하지 않습니다.", shortBase, pair[0], pair[1], verifyNote, goal)
	if !m.confirmWork(ctx, fmt.Sprintf("독립 구현 비교 · %s vs %s", pair[0], pair[1]), confirmBody) {
		return "", context.Canceled
	}
	tmpRoot, err := os.MkdirTemp("", "ollacode-duel-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpRoot)

	var wtDirs [2]string
	for i, p := range pair {
		wtDirs[i] = filepath.Join(tmpRoot, p)
		duelGitMu.Lock()
		_, err := runGit(ctx, dir, "worktree", "add", "--detach", wtDirs[i], base)
		duelGitMu.Unlock()
		if err != nil {
			duelRemoveWorktrees(dir, wtDirs[:i])
			return "", fmt.Errorf("격리 작업 공간 생성 실패(%s) · %w", p, err)
		}
	}
	defer duelRemoveWorktrees(dir, wtDirs[:])

	prompt := fmt.Sprintf("Implement the following goal independently in this isolated Git worktree. Do not commit, push, or switch branches (keep HEAD at %s). Keep changes focused and minimal.\n\nGoal: %s", base, goal)

	rec := &duelRecord{base: base, goal: goal, verify: verifyCmd}
	var wg sync.WaitGroup
	for i, p := range pair {
		wg.Go(func() {
			rec.entries[i] = duelRunOne(ctx, m.ext, p, wtDirs[i], base, prompt, verifyCmd)
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	st := m.ext.duel()
	st.mu.Lock()
	st.last = rec
	st.mu.Unlock()
	return duelReport(rec), nil
}

func duelRemoveWorktrees(dir string, paths []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	duelGitMu.Lock()
	defer duelGitMu.Unlock()
	for _, p := range paths {
		if p != "" {
			_, _ = runGit(ctx, dir, "worktree", "remove", "--force", p)
		}
	}
	_, _ = runGit(ctx, dir, "worktree", "prune")
}

func duelRunOne(ctx context.Context, x *extensions, p, wtDir, base, prompt, verifyCmd string) duelEntry {
	start := time.Now()
	e := duelEntry{provider: p}
	attemptCtx, cancel := context.WithTimeout(ctx, duelAttemptTime)
	defer cancel()

	_, err := duelAsk(attemptCtx, x, p, wtDir, prompt)
	e.duration = time.Since(start)
	if err != nil {
		e.err = err
		return e
	}
	head, err := runGit(attemptCtx, wtDir, "rev-parse", "HEAD")
	if err != nil {
		e.err = err
		return e
	}
	if strings.TrimSpace(head) != base {
		e.err = errors.New("HEAD 변경 감지 · 커밋하거나 브랜치를 바꾸지 않아야 합니다")
		return e
	}
	if _, err := runGit(attemptCtx, wtDir, "add", "-A", "--", "."); err != nil {
		e.err = err
		return e
	}
	patch, err := duelGitRaw(attemptCtx, wtDir, "diff", "--cached", "--binary", "--full-index", "--no-color", "--no-ext-diff", "--no-textconv", base, "--", ".")
	if err != nil {
		e.err = err
		return e
	}
	e.patch = patch
	if patch == "" {
		e.err = errors.New("변경 없음")
		return e
	}
	namesOut, err := runGit(attemptCtx, wtDir, "diff", "--cached", "--name-only", base, "--", ".")
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(namesOut), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			e.files = append(e.files, line)
			if duelDepFiles[strings.ToLower(path.Base(strings.ReplaceAll(line, `\`, "/")))] {
				e.deps = append(e.deps, line)
			}
		}
	}
	numOut, err := runGit(attemptCtx, wtDir, "diff", "--cached", "--numstat", base, "--", ".")
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(numOut), "\n") {
			fields := strings.Split(line, "\t")
			if len(fields) < 2 {
				continue
			}
			if a, err := strconv.Atoi(fields[0]); err == nil {
				e.added += a
			}
			if d, err := strconv.Atoi(fields[1]); err == nil {
				e.deleted += d
			}
		}
	}
	if verifyCmd != "" {
		e.verifyRan = true
		ok, logText, verr := duelVerify(attemptCtx, wtDir, verifyCmd)
		if verr != nil {
			e.verifyOK = false
			e.verifyLog = session.Mask(verr.Error())
		} else {
			e.verifyOK = ok
			e.verifyLog = session.Mask(logText)
		}
	}
	return e
}

func duelRunVerify(ctx context.Context, dir, cmdLine string) (bool, string, error) {
	var name string
	var args []string
	if runtime.GOOS == "windows" {
		name = "cmd"
		args = []string{"/d", "/s", "/c", cmdLine}
	} else {
		name = "sh"
		args = []string{"-c", cmdLine}
	}
	r, err := proc.Run(ctx, proc.Spec{Name: name, Dir: dir, Args: args, Timeout: duelVerifyTime, Limit: duelVerifyLimit})
	if err != nil {
		return false, "", err
	}
	out := jscompat.StripVT(strings.TrimSpace(string(r.Output)))
	if r.Reason != "" {
		return false, out, fmt.Errorf("검증 중단 · %s", r.Reason)
	}
	return r.Code == 0, out, nil
}

func duelReport(rec *duelRecord) string {
	shortBase := rec.base
	if len(shortBase) > 12 {
		shortBase = shortBase[:12]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "독립 구현 비교 · 기준 커밋 %s\n", shortBase)
	fmt.Fprintf(&b, "목표 · %s\n", rec.goal)
	if rec.verify != "" {
		fmt.Fprintf(&b, "검증 명령 · %s\n", rec.verify)
	} else {
		b.WriteString("검증 명령 · 미지정(--verify 로 같은 테스트를 실행할 수 있습니다)\n")
	}
	var applicable []string
	for _, e := range rec.entries {
		fmt.Fprintf(&b, "\n[%s] · %.1f초\n", e.provider, e.duration.Seconds())
		if e.err != nil {
			fmt.Fprintf(&b, "  상태 · 실패 · %s\n", session.Mask(e.err.Error()))
			continue
		}
		applicable = append(applicable, e.provider)
		fmt.Fprintf(&b, "  상태 · 패치 준비 완료 · 파일 %d개 (+%d / -%d)\n", len(e.files), e.added, e.deleted)
		if len(e.files) > 0 {
			b.WriteString("  변경 파일 · " + strings.Join(e.files, ", ") + "\n")
		}
		if len(e.deps) > 0 {
			b.WriteString("  의존성 변경 · " + strings.Join(e.deps, ", ") + "\n")
		} else {
			b.WriteString("  의존성 변경 · 없음\n")
		}
		if e.verifyRan {
			if e.verifyOK {
				b.WriteString("  검증 · 통과\n")
			} else {
				b.WriteString("  검증 · 실패\n")
			}
			if e.verifyLog != "" {
				b.WriteString("  검증 출력 · " + jscompat.OneLine(e.verifyLog, 220) + "\n")
			}
		} else {
			b.WriteString("  검증 · 미실행\n")
		}
	}
	if len(applicable) > 0 {
		fmt.Fprintf(&b, "\n적용은 자동 실행하지 않습니다 · 선택하려면 /duel apply %s", strings.Join(applicable, " 또는 "))
	} else {
		b.WriteString("\n적용 가능한 패치가 없습니다.")
	}
	return b.String()
}

func (m *chat) duelApply(ctx context.Context, dir, name string) (string, error) {
	st := m.ext.duel()
	st.mu.Lock()
	rec := st.last
	st.mu.Unlock()
	if rec == nil {
		return "", errors.New("적용할 비교 기록이 없습니다 · 먼저 /duel 을 실행하세요")
	}
	var chosen *duelEntry
	for i := range rec.entries {
		if rec.entries[i].provider == name {
			chosen = &rec.entries[i]
			break
		}
	}
	if chosen == nil || chosen.err != nil || chosen.patch == "" {
		return "", fmt.Errorf("%s 의 적용 가능한 패치가 없습니다", name)
	}
	base, err := duelCleanBase(ctx, dir)
	if err != nil {
		return "", err
	}
	if base != rec.base {
		return "", errors.New("현재 HEAD가 비교 기준 커밋과 다릅니다 · 다시 /duel 을 실행하세요")
	}
	if err := duelGitApply(ctx, dir, chosen.patch, true); err != nil {
		return "", fmt.Errorf("패치 적용 사전 검사 실패 · %w", err)
	}
	title := fmt.Sprintf("/duel apply · %s 구현을 원본 작업 폴더에 적용할까요?", name)
	if !m.confirmWork(ctx, title, chosen.patch) {
		return "", context.Canceled
	}
	if base2, err := duelCleanBase(ctx, dir); err != nil || base2 != rec.base {
		return "", errors.New("승인 중 작업 폴더 상태가 변경돼 적용을 중단했습니다")
	}
	if err := duelGitApply(ctx, dir, chosen.patch, false); err != nil {
		return "", fmt.Errorf("패치 적용 실패 · %w", err)
	}
	return fmt.Sprintf("%s 구현을 작업 폴더에 적용했습니다 · 파일 %d개 (+%d / -%d) · /diff 로 변경을 확인하세요", name, len(chosen.files), chosen.added, chosen.deleted), nil
}

func duelGitRaw(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	opts := []string{"--literal-pathspecs", "-c", "core.quotePath=false", "-c", "core.fsmonitor=false", "--no-pager"}
	cmd := exec.CommandContext(ctx, "git", append(opts, args...)...)
	cmd.Dir = dir
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "GIT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("git %s · %s", args[0], jscompat.OneLine(string(exit.Stderr), 200))
		}
		return "", err
	}
	return string(out), nil
}

func duelGitApply(ctx context.Context, dir, patch string, checkOnly bool) error {
	args := []string{"-c", "core.quotePath=false", "-c", "core.fsmonitor=false", "--no-pager", "apply"}
	if checkOnly {
		args = append(args, "--check")
	}
	args = append(args, "-")
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(patch)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "GIT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w · %s", err, jscompat.OneLine(string(out), 200))
	}
	return nil
}
