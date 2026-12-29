// Command qa-repro evaluates legacy API probes in isolated projects.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

var ids = []string{"QA-01", "QA-02", "QA-03", "QA-04", "QA-05", "QA-06", "QA-07", "QA-08", "QA-09", "QA-10", "QA-12"}

type result struct {
	ID         string         `json:"id"`
	Reproduced *bool          `json:"reproduced"`
	Evidence   map[string]any `json:"evidence"`
	Core       []string       `json:"core"`
	MS         int64          `json:"ms"`
	Path       string         `json:"path"`
}

func reproduced(id string, e map[string]any) (bool, error) {
	var invalid error
	number := func(k string) float64 {
		v, ok := e[k].(float64)
		if !ok {
			invalid = fmt.Errorf("invalid %s", k)
		}
		return v
	}
	flag := func(k string) bool {
		v, ok := e[k].(bool)
		if !ok {
			invalid = fmt.Errorf("invalid %s", k)
		}
		return v
	}
	str := func(k string) string {
		v, ok := e[k].(string)
		if !ok {
			invalid = fmt.Errorf("invalid %s", k)
		}
		return v
	}
	var bad bool
	switch id {
	case "QA-01":
		bad = flag("unsignedAcceptedWithSha256Only") && flag("sameBytesRejectedWhenKeyPresent")
	case "QA-02":
		bad = strings.Contains(str("serverSaw"), "sk-qa-fake")
	case "QA-03":
		bad = number("confirmCalls") != 2 || !flag("secondError") || flag("firstError")
	case "QA-04":
		bad = number("confirmCalls") == 0 && !flag("noteStillExists")
	case "QA-05":
		bad = number("confirmCalls") == 0 && flag("exposed")
	case "QA-06":
		bad = number("line") >= 0
	case "QA-07":
		bad = flag("plaintextPassword") || flag("plaintextApiKey") || number("sessionFilesKept") > 30
	case "QA-08":
		bad = flag("isError") || number("returnedChars") > 263000 || !flag("truncated")
	case "QA-09":
		bad = number("actualReturnMs") > 6000 || flag("grandchildAliveAfterReturn")
	case "QA-10":
		bad = !flag("isError") && number("returnedChars") > 1e6
	case "QA-12":
		for _, k := range []string{"jwt", "slack", "dbUrl", "openai"} {
			if str(k) != "가려짐" {
				bad = true
			}
		}
	default:
		return false, fmt.Errorf("unknown case %s", id)
	}
	return bad, invalid
}

func probe(root, script, id string, r *result) error {
	base, err := os.MkdirTemp("", "ollacode-qa-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(base)
	home, project := filepath.Join(base, "home"), filepath.Join(base, "project")
	for _, d := range []string{home, project} {
		if err := os.Mkdir(d, 0700); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", script, id)
	cmd.Dir = project
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "OLLACODE_TARGET=" + root}
	for _, k := range []string{"PATH", "PATHEXT", "ComSpec", "WINDIR", "ProgramFiles", "PSModulePath", "SystemRoot", "TEMP", "TMP"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if bytes.HasPrefix(line, []byte(`{"id"`)) {
			if err := json.Unmarshal(line, r); err != nil {
				return err
			}
		}
	}
	if r.ID != id || r.Evidence == nil {
		return fmt.Errorf("missing result %s", id)
	}
	if msg, ok := r.Evidence["error"]; ok {
		return fmt.Errorf("%v", msg)
	}
	bad, err := reproduced(id, r.Evidence)
	if err != nil {
		return err
	}
	r.Reproduced = &bad
	return nil
}

func run(args []string) error {
	if len(args) == 0 {
		args = ids
	}
	for _, id := range args {
		if !slices.Contains(ids, id) {
			return fmt.Errorf("unknown case %s", id)
		}
	}
	root, err := filepath.Abs(os.Getenv("OLLACODE_TARGET"))
	if err != nil {
		return err
	}
	script, err := filepath.Abs("qa-repro/cases.mjs")
	if err != nil {
		return err
	}
	pkg, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return err
	}
	var meta struct{ Version string }
	if err = json.Unmarshal(pkg, &meta); err != nil {
		return err
	}
	platform := runtime.GOOS
	if platform == "windows" {
		platform = "win32"
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	target := map[string]any{"root": root, "version": meta.Version, "core": nil}
	if _, err := os.Stat(filepath.Join(root, "src", "core.js")); err == nil {
		file := filepath.Join(root, "bin", "ollacode-core-"+platform+"-"+arch)
		if runtime.GOOS == "windows" {
			file += ".exe"
		}
		b, err := exec.Command(file, "-version").Output()
		core := map[string]any{"file": file, "version": strings.TrimSpace(string(b))}
		if err != nil {
			core["error"] = err.Error()
		}
		target["core"] = core
	}
	node, err := exec.Command("node", "--version").Output()
	if err != nil {
		return err
	}
	var results []result
	failed := 0
	for _, id := range args {
		start := time.Now()
		r := result{ID: id, Path: "js"}
		status := "재현 안 됨"
		if err := probe(root, script, id, &r); err != nil {
			r.ID = id
			r.Evidence = map[string]any{"error": err.Error()}
			r.Reproduced = nil
			status = "실행 오류"
			failed++
		} else if *r.Reproduced {
			status = "재현됨"
			failed++
		}
		r.MS = time.Since(start).Milliseconds()
		if len(r.Core) > 0 {
			r.Path = "go-판정"
			for _, c := range r.Core {
				if !strings.Contains(c, " external:") {
					r.Path = "go"
					break
				}
			}
		}
		results = append(results, r)
		fmt.Printf("%s  %s  [%s]  (%d ms)\n", id, status, r.Path, r.MS)
		for _, c := range r.Core {
			fmt.Println("  코어 ·", c)
		}
		b, _ := json.Marshal(r.Evidence)
		fmt.Println(" ", string(b))
	}
	data, err := json.MarshalIndent(map[string]any{"date": time.Now().UTC(), "node": strings.TrimSpace(string(node)), "platform": platform, "target": target, "results": results}, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile("qa-repro/results.json", data, 0600); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d QA failures", failed)
	}
	return nil
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
