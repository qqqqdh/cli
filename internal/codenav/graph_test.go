package codenav

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoGraphSourceLocations(t *testing.T) {
	dir := t.TempDir()
	src := "package demo\n//line fake.go:600\nfunc Target[T any](v T) {}\nfunc Run() {\n Target(1)\n Target[int](2)\n}\nfunc Shadow(Target func(int)) {Target(3)}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := server{root: root, path: dir}
	def, err := s.graphTool("graph_ask", args{"query": "TARGET"})
	if err != nil || !strings.Contains(def, "main.go:3  function  Target") {
		t.Fatalf("%s %v", def, err)
	}
	calls, err := s.graphTool("graph_callers", args{"symbol": "Target"})
	if err != nil || !strings.Contains(calls, "main.go:5  Run calls Target\nmain.go:6  Run calls Target") || strings.Contains(calls, "Shadow") {
		t.Fatalf("%s %v", calls, err)
	}
	overview, err := s.graphTool("graph_map", args{})
	if err != nil || !strings.Contains(overview, "Target (main.go:3, 2←)") {
		t.Fatalf("%s %v", overview, err)
	}
}

func TestDefinitionsOnlyIndex(t *testing.T) {
	dir := t.TempDir()
	src := "package demo\nfunc Target() {}\nfunc Run() { Target() }\nfunc Broken() {"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := server{root: root, path: dir}
	g, err := s.indexGo(false)
	if err != nil || len(g.calls) != 0 || g.partial != 1 {
		t.Fatalf("calls=%v partial=%d err=%v", g.calls, g.partial, err)
	}
	got, err := s.graphTool("graph_ask", args{"query": "Target"})
	if err != nil || !strings.Contains(got, "main.go:2  function  Target") || !strings.Contains(got, "Partial Go index: 1") {
		t.Fatalf("%s %v", got, err)
	}
}

func TestExactPackageSymbolsAtScale(t *testing.T) {
	var g sourceGraph
	for i := 0; i < 2000; i++ {
		g.addFile("part.go", "package demo\nconst PrefixTarget=1\nvar TargetSuffix int", false)
	}
	g.addFile("last.go", "package demo\nconst Target=1\nvar A, Value int", false)
	if !strings.Contains(g.definitions("target", 1), "last.go:2  const  Target") || !strings.Contains(g.definitions("Value", 1), "last.go:3  var  Value") {
		t.Fatal("exact symbol missing")
	}
}
