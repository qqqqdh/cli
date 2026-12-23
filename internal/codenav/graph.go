package codenav

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"sort"
	"strings"
)

func graphCatalog() []tool {
	return []tool{
		{"graph_map", "Go 프로젝트 구조. Map source directories, declared functions and types, and frequently called functions.", schema("path:string")},
		{"graph_ask", "Go 심볼 정의 검색. Find declared functions, methods, types, constants and variables by name and source line.", schema("query!:string limit:integer")},
		{"graph_callers", "Go 함수 호출 위치. Locate direct unqualified calls in the same package.", schema("symbol!:string")},
	}
}

type graphSymbol struct {
	name, kind, file, pkg string
	line                  int
	plainFunction         bool
}

type graphCall struct {
	caller, target, file, pkg string
	line                      int
}

type sourceGraph struct {
	symbols []graphSymbol
	calls   []graphCall
	files   []string
	partial int
}

// A generic invocation may wrap its function name in one or two syntax nodes.
// Selector calls and calls through variables need type information and are omitted.
func directFunction(expr ast.Expr) *ast.Ident {
	switch n := expr.(type) {
	case *ast.Ident:
		if n.Obj == nil || n.Obj.Kind == ast.Fun {
			return n
		}
	case *ast.IndexExpr:
		return directFunction(n.X)
	case *ast.IndexListExpr:
		return directFunction(n.X)
	case *ast.ParenExpr:
		return directFunction(n.X)
	}
	return nil
}

func (g *sourceGraph) addFile(name, source string, collectCalls bool) {
	loc := token.NewFileSet()
	f, err := parser.ParseFile(loc, name, source, 0)
	if err != nil {
		g.partial++
	}
	if f == nil || f.Name == nil || f.Name.Name == "" {
		return
	}
	g.files = append(g.files, name)
	pkg := path.Dir(name) + ":" + f.Name.Name
	for _, decl := range f.Decls {
		switch node := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range node.Specs {
				if v, ok := spec.(*ast.ValueSpec); ok {
					for _, id := range v.Names {
						if id.Name != "_" {
							g.symbols = append(g.symbols, graphSymbol{id.Name, node.Tok.String(), name, pkg, loc.PositionFor(id.Pos(), false).Line, false})
						}
					}
				}
				if t, ok := spec.(*ast.TypeSpec); ok {
					g.symbols = append(g.symbols, graphSymbol{
						t.Name.Name, "type", name, pkg, loc.PositionFor(t.Name.Pos(), false).Line, false,
					})
				}
			}
		case *ast.FuncDecl:
			g.symbols = append(g.symbols, graphSymbol{
				node.Name.Name, "function", name, pkg, loc.PositionFor(node.Name.Pos(), false).Line, node.Recv == nil,
			})
			if !collectCalls || node.Body == nil {
				continue
			}
			previous := map[graphCall]bool{}
			ast.Inspect(node.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if target := directFunction(call.Fun); target != nil {
						edge := graphCall{node.Name.Name, target.Name, name, pkg, loc.PositionFor(target.Pos(), false).Line}
						if !previous[edge] {
							g.calls = append(g.calls, edge)
							previous[edge] = true
						}
					}
				}
				return true
			})
		}
	}
}

func (s *server) indexGo(collectCalls bool) (sourceGraph, error) {
	var g sourceGraph
	err := fs.WalkDir(s.root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if name == "." {
				return walkErr
			}
			g.partial++
			return nil
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "vendor", "node_modules", "target":
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go") {
			return nil
		}
		input, err := readText(s.root, name)
		if err != nil {
			g.partial++
			return nil
		}
		g.addFile(name, input, collectCalls)
		return nil
	})
	if err != nil || !collectCalls {
		return g, err
	}
	// A call must resolve to exactly one declared package-level function.
	// Build-tag variants can declare the same name in the same package.
	defs := map[string]int{}
	for _, symbol := range g.symbols {
		if symbol.plainFunction {
			defs[symbol.pkg+"."+symbol.name]++
		}
	}
	edges := g.calls[:0]
	for _, edge := range g.calls {
		if defs[edge.pkg+"."+edge.target] == 1 {
			edges = append(edges, edge)
		}
	}
	g.calls = edges
	return g, nil
}

func (g sourceGraph) definitions(query string, limit int) string {
	query = strings.TrimSpace(query)
	if query == "" {
		return "empty query"
	}
	var matches []graphSymbol
	for _, symbol := range g.symbols {
		if strings.Contains(strings.ToLower(symbol.name), strings.ToLower(query)) {
			matches = append(matches, symbol)
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return strings.EqualFold(matches[i].name, query) && !strings.EqualFold(matches[j].name, query)
	})
	if len(matches) == 0 {
		return fmt.Sprintf("no symbol matches %q — the graph only indexes symbol NAMES; fall back to grep for content/text matches", query)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "symbol search %q — %d match(es)\n", query, len(matches))
	for _, symbol := range matches[:min(limit, len(matches))] {
		fmt.Fprintf(&b, "%s:%d  %s  %s\n", symbol.file, symbol.line, symbol.kind, symbol.name)
	}
	return b.String()
}

func (g sourceGraph) callers(name string) string {
	var lines []string
	for _, edge := range g.calls {
		if edge.target == name {
			lines = append(lines, fmt.Sprintf("%s:%d  %s calls %s", edge.file, edge.line, edge.caller, name))
		}
	}
	if len(lines) == 0 {
		return fmt.Sprintf("no static call edges to %q — name-based resolution only: method calls through traits/interfaces, aliases and dynamic dispatch are invisible here", name)
	}
	return fmt.Sprintf("callers of %s — %d edge(s)\n%s\n", name, len(lines), strings.Join(lines, "\n"))
}

func (g sourceGraph) overview(dir string) string {
	counts := map[string]int{}
	totalFiles, totalSymbols := 0, 0
	for _, file := range g.files {
		if dir == "." || strings.HasPrefix(file, dir+"/") {
			counts[path.Dir(file)]++
			totalFiles++
		}
	}
	if totalFiles == 0 {
		return fmt.Sprintf("no indexed Go files under %q", dir)
	}
	var dirs []string
	for d := range counts {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	symbols := map[string][]graphSymbol{}
	for _, symbol := range g.symbols {
		d := path.Dir(symbol.file)
		if counts[d] > 0 {
			symbols[d] = append(symbols[d], symbol)
			totalSymbols++
		}
	}
	incoming := map[string]int{}
	for _, edge := range g.calls {
		incoming[edge.pkg+"."+edge.target]++
	}
	var b strings.Builder
	title := "repo map"
	if dir != "." {
		title = "map of " + dir + "/"
	}
	fmt.Fprintf(&b, "%s — %d files · %d symbols · %d dirs\nGo AST · direct calls within a package\n", title, totalFiles, totalSymbols, len(dirs))
	for _, d := range dirs {
		fmt.Fprintf(&b, "%s/ — %d files · %d symbols", d, counts[d], len(symbols[d]))
		var hubs []graphSymbol
		for _, symbol := range symbols[d] {
			if symbol.plainFunction && incoming[symbol.pkg+"."+symbol.name] > 0 {
				hubs = append(hubs, symbol)
			}
		}
		sort.SliceStable(hubs, func(i, j int) bool {
			return incoming[hubs[i].pkg+"."+hubs[i].name] > incoming[hubs[j].pkg+"."+hubs[j].name]
		})
		var descriptions []string
		for _, symbol := range hubs[:min(len(hubs), 5)] {
			descriptions = append(descriptions, fmt.Sprintf("%s (%s:%d, %d←)", symbol.name, symbol.file, symbol.line, incoming[symbol.pkg+"."+symbol.name]))
		}
		if len(descriptions) > 0 {
			fmt.Fprintf(&b, "   hubs: %s", strings.Join(descriptions, ", "))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (s *server) graphTool(name string, a args) (string, error) {
	dir, err := s.relative(a.str("path"))
	if err != nil {
		return "", err
	}
	g, err := s.indexGo(name != "graph_ask")
	if err != nil {
		return "", err
	}
	var output string
	switch name {
	case "graph_ask":
		limit := a.num("limit", 20)
		if limit < 1 {
			return "", fmt.Errorf("limit must be positive")
		}
		output = g.definitions(a.str("query"), limit)
	case "graph_callers":
		output = g.callers(a.str("symbol"))
	case "graph_map":
		output = g.overview(dir)
	default:
		return "", fmt.Errorf("unknown graph tool: %s", name)
	}
	if g.partial > 0 {
		output += fmt.Sprintf("\nPartial Go index: %d unreadable or incomplete entries.", g.partial)
	}
	return output, nil
}
