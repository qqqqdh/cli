package main

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

func TestFieldCases(t *testing.T) {
	for mod, cases := range fieldCases {
		if len(cases) != 3 {
			t.Fatal(mod)
		}
		for _, s := range cases {
			if _, err := parser.ParseFile(token.NewFileSet(), "edge.go", s.test, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	root := filepath.Join(t.TempDir(), "project")
	dir := filepath.Join(root, "p0", "html")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeNew(root+".json", map[string]string{"module": "golang.org/x/net"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "olla_edge_test.go")
	if err := os.WriteFile(file, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if checkField(root) == nil {
		t.Fatal("accepted changed fixture")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "existing" {
		t.Fatal(err, string(b))
	}
}
func TestCompareAnswer(t *testing.T) {
	for in, want := range map[string]bool{`{"actual":0,"expected":-3,"init":"m := a[0]"}`: true, `{"expected":-3,"init":"a[0]"}`: false, "invalid": false} {
		if _, ok := compareAnswer(in); ok != want {
			t.Fatal(in)
		}
	}
}
