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
}

func TestExactPackageSymbolsAtScale(t *testing.T) {
	var g sourceGraph
	for i := 0; i < 2000; i++ {
		g.addFile("part.go", "package demo\nconst PrefixTarget=1\nvar TargetSuffix int")
	}
	g.addFile("last.go", "package demo\nconst Target=1\nvar A, Value int")
	if !strings.Contains(g.definitions("target", 1), "last.go:2  const  Target") || !strings.Contains(g.definitions("Value", 1), "last.go:3  var  Value") {
		t.Fatal("exact symbol missing")
	}
}
