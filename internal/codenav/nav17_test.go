package codenav

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNav17(t *testing.T) {
	if os.Getenv("OLLACODE_NAV17") != "1" {
		t.Skip("requires TypeScript language server")
	}
	dir := t.TempDir()
	write := func(f, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, f), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2500; i++ {
		write(fmt.Sprintf("file%d.go", i), fmt.Sprintf("package demo\nconst OtherTarget%d=1\n", i))
	}
	write("zz.go", "package demo\nvar Target int\n")
	write("tsconfig.json", "{}")
	write("a.ts", "export function triple(x:number){return x*3;}")
	write("b.ts", "import {triple} from './a';\nconst n = triple(1);\n")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := server{root: root, path: dir}
	out, err := s.graphTool("graph_ask", args{"query": "target", "limit": float64(1)})
	if err != nil || !strings.Contains(out, "zz.go:2  var  Target") {
		t.Fatal(out, err)
	}
	for _, tc := range []struct {
		op, file, want string
		line, col      float64
	}{{"goToDefinition", "b.ts", "a.ts", 2, 13}, {"findReferences", "a.ts", "b.ts", 1, 18}} {
		out, err := s.lspTool(args{"operation": tc.op, "filePath": tc.file, "line": tc.line, "character": tc.col})
		if err != nil || !strings.Contains(out, tc.want) {
			t.Fatal(tc.op, out, err)
		}
	}
}
