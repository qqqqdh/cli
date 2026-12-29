// Command diff compares the 2.0.22 source tree with the current tree.
// Only calls into JS application modules and the desktop bridge require Node.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const baseline = "bb10f2f"

type row = map[string]any
type report struct {
	Tools   []row `json:"tools"`
	Chat    []row `json:"chat"`
	CLI     []row `json:"cli"`
	Desktop []row `json:"desktop"`
}
type tree struct{ kind, dir, tmp, here string }

func (t tree) box(name string) (string, []string, error) {
	root := filepath.Join(t.tmp, name, t.kind)
	cwd, home := filepath.Join(root, "project"), filepath.Join(root, "home")
	for _, d := range []string{cwd, home} {
		if err := os.MkdirAll(d, 0700); err != nil {
			return "", nil, err
		}
	}
	env := []string{"HOME=" + home, "USERPROFILE=" + home, "NO_COLOR=1"}
	if runtime.GOOS == "windows" {
		// Keep PowerShell's asynchronous module index outside the project under test.
		env = append(env, "LOCALAPPDATA="+home, "APPDATA="+home, "PSModuleAnalysisCachePath="+filepath.Join(home, "ModuleAnalysisCache"))
	}
	for _, key := range []string{"PATH", "PATHEXT", "SystemRoot", "ComSpec", "TEMP", "TMP", "LANG"} {
		if s := os.Getenv(key); s != "" {
			env = append(env, key+"="+s)
		}
	}
	return cwd, env, nil
}

func output(name string, args ...string) ([]byte, error) {
	c := exec.Command(name, args...)
	c.Stderr = os.Stderr
	return c.Output()
}

func (t tree) worker(name string, indices []int, cases []scenario) ([]row, error) {
	cwd, env, err := t.box(name)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join(t.here, "testdata", "api.mjs"), t.dir)
	cmd.Dir, cmd.Env, cmd.Stderr = cwd, env, os.Stderr
	timer := time.AfterFunc(150*time.Second, cancel)
	defer timer.Stop()
	var fixtures []row
	if name == "cli" {
		data, err := os.ReadFile(filepath.Join(t.tmp, "help"))
		if err != nil {
			return nil, err
		}
		path := filepath.Join(t.tmp, "fakebin")
		if t.kind == "go" {
			// Keep the fake PATH and home local to the replay process.
			cmd = exec.CommandContext(ctx, coreFake(t.tmp), "--replay")
			cmd.Dir, cmd.Stderr = cwd, os.Stderr
		} else {
			path += string(os.PathListSeparator) + os.Getenv("PATH")
		}
		cmd.Env = append(env, "FAKE_HELP="+string(data), "PATH="+path)
		data, err = os.ReadFile(filepath.Join(t.here, "cli-fixtures.json"))
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &fixtures); err != nil || len(fixtures) == 0 {
			return nil, errors.New("missing CLI fixtures")
		}
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			cmd.Wait()
		}
	}()
	enc, dec := json.NewEncoder(in), json.NewDecoder(out)
	var rows []row
	dir := filepath.Join(cwd, "case")
	call := func(req row) (row, error) {
		if err := enc.Encode(req); err != nil {
			return nil, err
		}
		for n := 0; ; n++ {
			var v row
			if err := dec.Decode(&v); err != nil {
				return nil, fmt.Errorf("%s %s: %w", t.kind, name, err)
			}
			if v["confirm"] != true {
				return v, nil
			}
			s, ok := req["scenario"].(scenario)
			if !ok {
				return nil, errors.New("unexpected approval")
			}
			if err := prepare(dir, s.change); err != nil {
				return nil, err
			}
			answer := row{"allow": false}
			if n < len(s.Answers) {
				answer = s.Answers[n]
			}
			if err := enc.Encode(answer); err != nil {
				return nil, err
			}
		}
	}
	for _, f := range fixtures {
		timer.Reset(90 * time.Second)
		v, err := call(row{"fixture": f})
		if err != nil {
			return nil, err
		}
		if v["name"] != f["name"] {
			return nil, errors.New("CLI fixture mismatch")
		}
		normalizeCLI(v)
		rows = append(rows, v)
	}
	home := filepath.Join(filepath.Dir(cwd), "home")
	cfg := filepath.Join(home, ".ollacode", "config.json")
	for _, i := range indices {
		timer.Reset(150 * time.Second)
		if err = os.RemoveAll(dir); err != nil {
			return nil, err
		}
		if err = os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
		if err = os.Remove(cfg); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if c := cases[i].Config; c != nil {
			if err = os.MkdirAll(filepath.Dir(cfg), 0700); err != nil {
				return nil, err
			}
			if err = os.WriteFile(cfg, []byte(*c), 0600); err != nil {
				return nil, err
			}
		}
		if err = prepare(dir, cases[i].setup); err != nil {
			return nil, fmt.Errorf("%s: %w", cases[i].Name, err)
		}
		v, err := call(row{"scenario": cases[i]})
		if err != nil {
			return nil, err
		}
		if v["name"] != cases[i].Name {
			return nil, fmt.Errorf("case %d mismatch", i)
		}
		if v["files"], err = snapshot(dir); err != nil {
			return nil, err
		}
		if _, err = call(row{"undo": true}); err != nil {
			return nil, err
		}
		if v["undone"], err = snapshot(dir); err != nil {
			return nil, err
		}
		screen, ok := v["screen"].(string)
		if !ok {
			return nil, fmt.Errorf("missing screen for %s", cases[i].Name)
		}
		v["screen"] = normalizeScreen(screen, filepath.Dir(cwd))
		rows = append(rows, v)
	}
	if err = in.Close(); err != nil {
		return nil, err
	}
	if err = cmd.Wait(); err != nil {
		return nil, err
	}
	if name == "cli" {
		return rows, nil
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	text := string(data)
	for _, p := range [][2]string{{dir, "<CWD>"}, {cwd, "<PROJECT>"}, {home, "<HOME>"}, {filepath.Dir(cwd), "<BOX>"}} {
		escaped, _ := json.Marshal(p[0])
		text = strings.ReplaceAll(text, string(escaped[1:len(escaped)-1]), p[1])
		text = strings.ReplaceAll(text, filepath.ToSlash(p[0]), p[1])
	}
	err = json.Unmarshal([]byte(text), &rows)
	return rows, err
}

var spinner = regexp.MustCompile("\\r[^\\r\\n]*")
var ansi = regexp.MustCompile("\\x1b\\[[0-9;?]*[A-Za-z]")

// As in provider.TestRecordedOutputMatches, stderr can arrive before the
// malformed stdout line. Only this exact pair of diagnostics is equivalent.
func normalizeCLI(v row) {
	const prefix = "codex CLI 실행 실패 (7): "
	e, ok := v["error"].([]any)
	if v["name"] == "codex 비정상 종료" && ok && len(e) == 2 && e[0] == "Error" && e[1] == prefix+"boom\n\nnot json" {
		e[1] = prefix + "not jsonboom"
	}
}

func normalizeScreen(screen, box string) string {
	screen = ansi.ReplaceAllString(spinner.ReplaceAllString(screen, ""), "")
	// A clipped preview can expose just the first letter of the js/go directory.
	clipped := box[:len(box)-1] + "…"
	return strings.NewReplacer(clipped, "<BOX>…", filepath.ToSlash(clipped), "<BOX>…").Replace(screen)
}

func snapshot(dir string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = fmt.Sprintf("%x", sha256.Sum256(b))
		return nil
	})
	return files, err
}

func result(r row) string {
	rows, _ := r["results"].([]any)
	if len(rows) == 0 {
		return ""
	}
	first, _ := rows[0].(row)
	text, _ := first["text"].(string)
	return text
}

func allowed(a, b row) bool {
	if a["name"] != b["name"] {
		return false
	}
	switch a["name"] {
	case "read · 경로 NUL":
		return runtime.GOOS == "windows" && strings.Contains(result(a), "ENOENT") && result(b) == "ERROR: 링크 또는 특수 파일 차단"
	case "glob {.,x}./*":
		return result(a) == "../case" && result(b) == "No files matched"
	}
	return false
}

func run(save bool) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "ollacode-diff-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	tmp, err = filepath.EvalSymlinks(tmp)
	if err != nil {
		return err
	}
	// Import baseline modules from under the repository to share node_modules without a junction.
	base, err := os.MkdirTemp(root, ".diff-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(base)
	archive := filepath.Join(tmp, "base.tar")
	if _, err = output("git", "archive", "-o", archive, baseline, "bin", "src", "skills", "package.json"); err != nil {
		return err
	}
	tar := "tar"
	ext := ""
	if runtime.GOOS == "windows" {
		tar = filepath.Join(os.Getenv("SystemRoot"), "System32", "tar.exe")
		ext = ".exe"
	}
	if _, err = output(tar, "-xf", archive, "-C", base); err != nil {
		return err
	}
	here := filepath.Join(root, "test", "diff")
	cases, err := scenarios(here, runtime.GOOS)
	if err != nil {
		return err
	}
	names := make([]string, len(cases))
	for i, s := range cases {
		names[i] = s.Name
	}
	offset := slices.Index(names, "shell · 시간 초과")
	if offset < 0 || offset+1 >= len(names) || names[offset+1] != "shell · 시간 초과 전 출력" {
		return errors.New("missing timeout probes")
	}
	shards := max(1, min(4, runtime.GOMAXPROCS(0)/2))
	if runtime.GOOS == "windows" {
		shards = 1
	}
	trees := []tree{{"js", base, tmp, here}, {"go", root, tmp, here}}
	reports := [2]report{}
	for i, t := range trees {
		probes, e := t.worker("tools-timed", []int{offset, offset + 1}, cases)
		if e != nil {
			return e
		}
		if len(probes) != 2 || !strings.HasSuffix(result(probes[0]), "[timeout]") || result(probes[1]) != "a\n[timeout]" {
			return fmt.Errorf("%s failed timeout probes: %v", t.kind, probes)
		}
		reports[i].Tools = make([]row, len(names))
		copy(reports[i].Tools[offset:], probes)
	}
	fake := filepath.Join(tmp, "fakebin")
	if err = os.Mkdir(fake, 0700); err != nil {
		return err
	}
	codex := coreFake(tmp)
	if _, err = output("go", "build", "-o", codex, "./test/diff/fakecli"); err != nil {
		return err
	}
	for _, n := range []string{"agy", "claude"} {
		if err = os.Link(codex, filepath.Join(fake, n+ext)); err != nil {
			return err
		}
	}
	source, err := os.ReadFile(filepath.Join(base, "src", "runtime.js"))
	if err != nil {
		return err
	}
	help := regexp.MustCompile("--[a-z][a-z-]+").FindAllString(string(source), -1)
	if err = os.WriteFile(filepath.Join(tmp, "help"), []byte(strings.Join(help, " ")), 0600); err != nil {
		return err
	}
	bridge := os.Getenv("OLLACODE_DESKTOP")
	if bridge == "" {
		bridge = filepath.Join(filepath.Dir(root), "ollacode.mjs")
	}
	if _, e := os.Stat(bridge); os.IsNotExist(e) {
		bridge = ""
	} else if e != nil {
		return e
	}
	var wg sync.WaitGroup
	failures := make(chan error, 2*(shards+3))
	for i, t := range trees {
		r := &reports[i]
		for j := range shards {
			wg.Go(func() {
				var indices []int
				for k := j; k < len(names)-2; k += shards {
					idx := k
					if idx >= offset {
						idx += 2
					}
					indices = append(indices, idx)
				}
				part, e := t.worker("tools-"+strconv.Itoa(j), indices, cases)
				if e != nil {
					failures <- e
					return
				}
				if len(part) != (len(names)-2+shards-1-j)/shards {
					failures <- fmt.Errorf("shard %d length", j)
					return
				}
				for k, v := range part {
					index := k*shards + j
					if index >= offset {
						index += 2
					}
					r.Tools[index] = v
				}
			})
		}
		wg.Go(func() {
			var e error
			r.CLI, e = t.worker("cli", nil, nil)
			if e != nil {
				failures <- e
			}
		})
		wg.Go(func() {
			var e error
			r.Chat, e = t.replay("")
			if e != nil {
				failures <- e
			}
		})
		if bridge != "" {
			wg.Go(func() {
				var e error
				r.Desktop, e = t.replay(bridge)
				if e != nil {
					failures <- e
				}
			})
		}
	}
	wg.Wait()
	close(failures)
	for e := range failures {
		return e
	}
	for _, r := range reports {
		for i, v := range r.Tools {
			if v["name"] != names[i] {
				return fmt.Errorf("wrong tool order at %d", i)
			}
		}
	}
	a, b := reports[0], reports[1]
	safer, bad := 0, 0
	for _, pair := range [][2][]row{{a.Tools, b.Tools}, {a.Chat, b.Chat}, {a.CLI, b.CLI}, {a.Desktop, b.Desktop}} {
		if len(pair[0]) != len(pair[1]) {
			return errors.New("case count mismatch")
		}
		for i, x := range pair[0] {
			y := pair[1][i]
			if reflect.DeepEqual(x, y) {
				continue
			}
			if allowed(x, y) {
				safer++
				continue
			}
			bad++
			l, _ := json.Marshal(x)
			r, _ := json.Marshal(y)
			fmt.Printf("DIFF %v\nJS %.700s\nGO %.700s\n", x["name"], l, r)
		}
	}
	version, err := output(core(root), "-version")
	if err != nil {
		return err
	}
	fmt.Printf("차등 비교 · 도구 %d · 대화 %d · 외부 CLI %d · 데스크톱 %d · 차이 %d · 의도한 차이 %d · 기준 %s · 코어 %s\n", len(a.Tools), len(a.Chat), len(a.CLI), len(a.Desktop), bad, safer, baseline, bytes.TrimSpace(version))
	if bridge == "" {
		fmt.Println("데스크톱 미실행 (ollacode.mjs 없음)")
	}
	if bad != 0 {
		return errors.New("unexpected differences")
	}
	if save {
		node, err := output("node", "--version")
		if err != nil {
			return err
		}
		snapshot, err := json.MarshalIndent(struct {
			Baseline string `json:"baseline"`
			Node     string `json:"node"`
			report
		}{baseline, strings.TrimSpace(string(node)), a}, "", " ")
		if err != nil {
			return err
		}
		snapshot = regexp.MustCompile("[^'\"\\s]*ollacode-diff-[^'\"\\s…]*").ReplaceAll(snapshot, []byte("<TMP>"))
		snapshot = regexp.MustCompile("(?i)([a-z]:[\\\\/]+users|/users|/home)[\\\\/][^'\"\\s…]*").ReplaceAll(snapshot, []byte("<TMP>"))
		return os.WriteFile(filepath.Join(here, "baseline-"+platform()+".json"), append(snapshot, '\n'), 0600)
	}
	return nil
}
func coreFake(tmp string) string {
	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(tmp, "fakebin", name)
}
func platform() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}
func core(root string) string {
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	file := filepath.Join(root, "bin", "ollacode-core-"+platform()+"-"+arch)
	if runtime.GOOS == "windows" {
		file += ".exe"
	}
	return file
}
func main() {
	save := flag.Bool("save", false, "save baseline")
	flag.Parse()
	if err := run(*save); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
