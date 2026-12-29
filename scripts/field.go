package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/team"
)

type fieldCase struct{ dir, pkg, task, test string }

var fieldCases = map[string][]fieldCase{
	"golang.org/x/tools": {{"go/ast/astutil", "astutil", "func OllaHasAlias(f *ast.File, alias string) bool. Find explicit nonempty import alias by exact name, ignore nil file, nil specs and unnamed imports. Use go/ast.", `package astutil
import ("testing";"go/ast")
func TestOllaField(t *testing.T){f:=&ast.File{Imports:[]*ast.ImportSpec{nil,{}, {Name:ast.NewIdent("foo")}}};if !OllaHasAlias(f,"foo")||OllaHasAlias(f,"")||OllaHasAlias(nil,"a")||OllaHasAlias(f,"Foo"){t.Fatal()}}
`},
		{"container/intsets", "intsets", "func OllaCommon(a,b []int) []int. Use Sparse to return sorted distinct intersection including negatives without modifying inputs.", `package intsets
import ("testing";"reflect")
func TestOllaField(t *testing.T){a:=[]int{3,-1,3,8};if !reflect.DeepEqual(OllaCommon(a,[]int{8,8,-1}),[]int{-1,8})||a[0]!=3||len(OllaCommon(nil,a))!=0{t.Fatal()}}
`},
		{"go/cfg", "cfg", "func OllaLeaves(start *Block) int. Count distinct reachable blocks with no non-nil successor, including start. Ignore nil edges. Handle cycles. Nil start returns zero.", `package cfg
import ("testing")
func TestOllaField(t *testing.T){a,b,c:=&Block{},&Block{},&Block{};a.Succs=[]*Block{b,b,a,c,nil};c.Succs=[]*Block{nil};if OllaLeaves(a)!=2||OllaLeaves(nil)!=0||OllaLeaves(c)!=1{t.Fatal()}}
`}},
	"golang.org/x/net": {{"html", "html", "func OllaImages(root *Node) []string. Walk subtree including root in document order collecting first nonempty src attribute from each img element. Ignore comments and nil root. Preserve duplicates.", `package html
import ("testing";"strings")
func TestOllaField(t *testing.T){doc,err:=Parse(strings.NewReader("<img src=a><!--<img src=b>--><img><img src=a><img src=c>"));if err!=nil||strings.Join(OllaImages(doc),",")!="a,a,c"||len(OllaImages(nil))!=0{t.Fatal()}}
`},
		{"http/httpguts", "httpguts", "func OllaAllowed(name,value string) bool. Require ValidHeaderFieldName and ValidHeaderFieldValue and disallow Host and Connection case insensitively.", `package httpguts
import ("testing")
func TestOllaField(t *testing.T){if OllaAllowed("Host","x")||OllaAllowed("cOnnection","x")||OllaAllowed("bad key","x")||OllaAllowed("X","a\nb")||!OllaAllowed("X","yes"){t.Fatal()}}
`},
		{"html/atom", "atom", "func OllaKnown(names []string) int. Count distinct known nonzero atoms using Lookup after lowercasing names. Ignore unknowns.", `package atom
import ("testing")
func TestOllaField(t *testing.T){if OllaKnown([]string{"div","DIV","img","zzzUnknown",""})!=2||OllaKnown(nil)!=0{t.Fatal()}}
`}},
}
var choices = map[string]team.Model{
	"claude":      {Model: "sonnet", Effort: "high"},
	"codex":       {Model: "gpt-6.3-astra", Effort: "medium"},
	"antigravity": {Model: "gemini-4-neon-medium", Effort: "medium"},
}

func fieldGit(dir string, args ...string) ([]string, error) {
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Stderr = os.Stderr
	b, err := c.Output()
	return strings.Split(strings.ReplaceAll(strings.TrimSpace(string(b)), "\r\n", "\n"), "\n"), err
}
func field(source, root string) error {
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		return errors.New("field destination must be new")
	}
	if _, err := fieldGit(".", "clone", "-q", "--no-hardlinks", "-c", "core.autocrlf=false", "--", source, root); err != nil {
		return err
	}
	files, err := fieldGit(root, "ls-files")
	if err != nil {
		return err
	}
	mod, err := os.ReadFile(filepath.Join(root, "p0", "go.mod"))
	if err != nil {
		return err
	}
	words := strings.Fields(string(mod))
	if len(words) < 2 || words[0] != "module" || fieldCases[words[1]] == nil {
		return errors.New("unknown field module")
	}
	module := words[1]
	plan := team.Plan{}
	var want []string
	for i, name := range []string{"claude", "codex", "antigravity"} {
		s := fieldCases[module][i]
		f := "p0/" + s.dir + "/olla_feature.go"
		want = append(want, f)
		plan[name] = team.Task{Task: "Only create " + f + " in existing package " + s.pkg + " with " + s.task + " Standard library only, no commands, no tests, no commits, no other changes.", After: []string{}}
	}
	h, err := config.UserHome()
	if err != nil {
		return err
	}
	client := provider.Client{Home: h, Start: provider.Start}
	opt := team.Options{Home: h, Models: choices, Launch: client.Run, Confirm: func(string, string) bool { return true }}
	var run *team.Run
	record, err := h.Track(context.Background(), root, "field", 0, func(s string) { fmt.Println(s) }, func(ctx context.Context) error {
		var e error
		run, e = team.Start(ctx, root, plan, opt)
		return e
	})
	if err != nil {
		return err
	}
	var state struct {
		Workers map[string]struct {
			team.Model
			Started, Ended int64
			Provider       string
		}
	}
	if err := readJSON(filepath.Join(run.Dir(), "state.json"), &state); err != nil {
		return err
	}
	if len(state.Workers) != 3 || run.Status() != "적용 대기" {
		return fmt.Errorf("incomplete field run: %s", run.Status())
	}
	var firstEnd, lastStart int64 = math.MaxInt64, 0
	for name, choice := range choices {
		w := state.Workers[name]
		if w.Provider != name || w.Model != choice || w.Started <= 0 {
			return fmt.Errorf("unexpected worker %s", name)
		}
		firstEnd = min(firstEnd, w.Ended)
		lastStart = max(lastStart, w.Started)
	}
	overlap := firstEnd - lastStart
	if overlap <= 0 {
		return errors.New("no three-way overlap")
	}
	changed, err := fieldGit(filepath.Join(run.Dir(), "merged"), "diff", "--cached", "--name-only")
	if err != nil {
		return err
	}
	slices.Sort(want)
	slices.Sort(changed)
	if !slices.Equal(want, changed) {
		return fmt.Errorf("unexpected changes %q", changed)
	}
	if err := run.Apply(context.Background(), nil); err != nil {
		return err
	}
	for _, f := range want {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			return err
		}
	}
	audit, err := h.Usage(root, "audit")
	if err != nil {
		return err
	}
	n := 0
	for _, f := range files {
		if strings.HasPrefix(f, "p0/") {
			n++
		}
	}
	return writeNew(root+".json", map[string]any{"module": module, "files": len(files), "moduleFiles": n, "id": filepath.Base(run.Dir()), "changed": changed, "overlap": overlap, "workers": state.Workers, "record": record, "audit": audit})
}

func writeNew(name string, value any) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(f).Encode(value), f.Close())
}
func checkField(root string) error {
	var info struct{ Module string }
	if err := readJSON(root+".json", &info); err != nil {
		return err
	}
	cases := fieldCases[info.Module]
	if len(cases) == 0 {
		return errors.New("unknown field module")
	}
	dir := filepath.Join(root, "p0")
	tree, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer tree.Close()
	args := []string{"test", "-count=1"}
	for _, s := range cases {
		path := filepath.Join(s.dir, "olla_edge_test.go")
		f, err := tree.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_, err = f.WriteString(s.test)
			if err = errors.Join(err, f.Close()); err != nil {
				return err
			}
		} else if !os.IsExist(err) {
			return err
		}
		b, err := tree.ReadFile(path)
		if err != nil {
			return err
		}
		if string(b) != s.test {
			return fmt.Errorf("test mismatch: %s", path)
		}
		args = append(args, "./"+s.dir)
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
