package codenav

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/proc"
)

// The test executable doubles as a stdio language server. It asks the client
// for configuration before returning a hover and verifies the opened document.
func TestLSPFixtureProcess(t *testing.T) {
	if os.Getenv("OLLACODE_LSP_FIXTURE") != "1" {
		return
	}
	tp := lspTransport{in: os.Stdout, out: bufio.NewReader(os.Stdin)}
	opened := false
	for {
		m, err := tp.frame()
		if err != nil {
			os.Exit(2)
		}
		var method string
		_ = json.Unmarshal(m["method"], &method)
		reply := object{"id": m["id"]}
		switch method {
		case "initialize":
			reply["result"] = object{"capabilities": object{"hoverProvider": true}}
		case "initialized":
			continue
		case "textDocument/didOpen":
			var p struct {
				TextDocument struct{ Text, URI, LanguageID string }
			}
			if json.Unmarshal(m["params"], &p) != nil || p.TextDocument.Text != "package 변수" || !strings.Contains(p.TextDocument.URI, "%20") || p.TextDocument.LanguageID != "go" {
				os.Exit(3)
			}
			opened = true
			continue
		case "textDocument/hover":
			if !opened {
				os.Exit(4)
			}
			if err = tp.write(object{"method": "workspace/configuration", "id": "srv-1", "params": object{"items": []object{{"section": "gopls"}}}}); err != nil {
				os.Exit(5)
			}
			config, e := tp.frame()
			if e != nil || string(config["result"]) != "[null]" {
				os.Exit(6)
			}
			reply["result"] = object{"contents": "fixture result"}
		case "shutdown":
			reply["result"] = nil
		case "exit":
			os.Exit(0)
		default:
			os.Exit(7)
		}
		if err = tp.write(reply); err != nil {
			os.Exit(8)
		}
	}
}

func TestLanguageServerExchange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := proc.StreamSpec{Name: os.Args[0], Args: []string{"-test.run=^TestLSPFixtureProcess$"}, Env: append(os.Environ(), "OLLACODE_LSP_FIXTURE=1")}
	dir := t.TempDir()
	file := filepath.Join(dir, "a b.go")
	result, err := runLanguageQuery(ctx, cmd, dir, file, "go", "package 변수", "textDocument/hover", object{"textDocument": object{"uri": localFileURI(file)}, "position": object{"line": 0, "character": 3}})
	if err != nil || !strings.Contains(string(result), "fixture result") {
		t.Fatalf("%s: %v", result, err)
	}
}

func TestInstalledGoplsDefinition(t *testing.T) {
	if os.Getenv("OLLACODE_TEST_GOPLS") != "1" {
		t.Skip("set OLLACODE_TEST_GOPLS=1 to exercise an installed gopls")
	}
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	dir := t.TempDir()
	for name, data := range map[string]string{"go.mod": "module example.com/probe\n\ngo 1.20\n", "probe.go": "package probe\nfunc Target(){}\nfunc Run(){ Target() }\n"} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := server{root: root, path: dir}
	result, err := s.lspTool(args{"operation": "goToDefinition", "filePath": "probe.go", "line": float64(3), "character": float64(15)})
	if err != nil || !strings.Contains(result, "probe.go") || !strings.Contains(result, fmt.Sprintf("%q: 1", "line")) {
		t.Fatalf("%s %v", result, err)
	}
}
