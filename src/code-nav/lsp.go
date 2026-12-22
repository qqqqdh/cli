package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func lspCatalog() []tool {
	return []tool{{"lsp", "언어 서버로 정의·참조 조회. Query an installed local language server. Positions use one-based lines and UTF-16 characters. Supports definitions, references, hover, document/workspace symbols, implementation, type definition and call hierarchy.", schema("operation!:string filePath!:string line:integer character:integer query:string")}}
}

type lspServerSpec struct {
	language, program, nodeEntry string
	arguments                    []string
}

func languageServerFor(ext string) (lspServerSpec, bool) {
	switch strings.ToLower(ext) {
	case ".go":
		return lspServerSpec{"go", "gopls", "", nil}, true
	case ".rs":
		return lspServerSpec{"rust", "rust-analyzer", "", nil}, true
	case ".c", ".h":
		return lspServerSpec{"c", "clangd", "", nil}, true
	case ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx":
		return lspServerSpec{"cpp", "clangd", "", nil}, true
	case ".py", ".pyi":
		return lspServerSpec{"python", "pyright-langserver", "pyright/langserver.index.js", []string{"--stdio"}}, true
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		language := "javascript"
		switch ext {
		case ".jsx":
			language = "javascriptreact"
		case ".tsx":
			language = "typescriptreact"
		case ".ts", ".mts", ".cts":
			language = "typescript"
		}
		return lspServerSpec{language, "typescript-language-server", "typescript-language-server/lib/cli.mjs", []string{"--stdio"}}, true
	}
	return lspServerSpec{}, false
}

func (s lspServerSpec) command(ctx context.Context) (*exec.Cmd, error) {
	if s.program == "typescript-language-server" {
		if entry := os.Getenv("OLLACODE_JS_LSP"); entry != "" {
			node := os.Getenv("OLLACODE_NODE")
			if node == "" {
				node = "node"
			}
			return exec.CommandContext(ctx, node, append([]string{entry}, s.arguments...)...), nil
		}
	}
	exe, err := exec.LookPath(s.program)
	if err != nil {
		return nil, fmt.Errorf("Local language server %s is unavailable for %s. Use grep/read instead.", s.program, s.language)
	}
	// npm on Windows generates batch shims. Invoke the installed Node entry
	// directly, so paths from requests never enter a command interpreter.
	switch strings.ToLower(filepath.Ext(exe)) {
	case ".cmd", ".bat":
		if s.nodeEntry != "" {
			entry := filepath.Join(filepath.Dir(exe), "node_modules", filepath.FromSlash(s.nodeEntry))
			if info, e := os.Stat(entry); e == nil && info.Mode().IsRegular() {
				if node, e := exec.LookPath("node"); e == nil {
					return exec.CommandContext(ctx, node, append([]string{entry}, s.arguments...)...), nil
				}
			}
		}
		return nil, fmt.Errorf("Cannot locate the installed Node entry for %s", s.program)
	}
	return exec.CommandContext(ctx, exe, s.arguments...), nil
}

func localFileURI(name string) string {
	p := filepath.ToSlash(name)
	switch {
	case strings.HasPrefix(p, "//?/UNC/"):
		p = "//" + strings.TrimPrefix(p, "//?/UNC/")
	case strings.HasPrefix(p, "//?/"):
		p = strings.TrimPrefix(p, "//?/")
	}
	if strings.HasPrefix(p, "//") {
		host, rest, _ := strings.Cut(strings.TrimPrefix(p, "//"), "/")
		return (&url.URL{Scheme: "file", Host: host, Path: "/" + rest}).String()
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

type lspDiagnostics struct{ buf bytes.Buffer }

func (d *lspDiagnostics) Write(p []byte) (int, error) {
	if n := min(len(p), 4096-d.buf.Len()); n > 0 {
		d.buf.Write(p[:n])
	}
	return len(p), nil
}

var lspMethods = map[string]string{
	"goToDefinition":       "textDocument/definition",
	"findReferences":       "textDocument/references",
	"hover":                "textDocument/hover",
	"documentSymbol":       "textDocument/documentSymbol",
	"workspaceSymbol":      "workspace/symbol",
	"goToImplementation":   "textDocument/implementation",
	"goToTypeDefinition":   "textDocument/typeDefinition",
	"prepareCallHierarchy": "textDocument/prepareCallHierarchy",
	"incomingCalls":        "callHierarchy/incomingCalls",
	"outgoingCalls":        "callHierarchy/outgoingCalls",
}

type lspTransport struct {
	in        io.Writer
	out       *bufio.Reader
	workspace object
}

func (t *lspTransport) write(msg object) error {
	msg["jsonrpc"] = "2.0"
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(t.in, "Content-Length: %d\r\n\r\n", len(b)); err != nil {
		return err
	}
	_, err = t.in.Write(b)
	return err
}

func (t *lspTransport) frame() (map[string]json.RawMessage, error) {
	size := -1
	for i := 0; ; i++ {
		if i >= 32 {
			return nil, errors.New("too many LSP headers")
		}
		b, err := t.out.ReadSlice('\n')
		if err != nil {
			return nil, err
		}
		line := strings.TrimSpace(string(b))
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(name, "Content-Length") {
			size, err = strconv.Atoi(strings.TrimSpace(value))
			if err != nil || size < 0 || size > 32<<20 {
				return nil, errors.New("invalid LSP content length")
			}
		}
	}
	if size < 0 {
		return nil, errors.New("missing LSP content length")
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(t.out, body); err != nil {
		return nil, err
	}
	var v map[string]json.RawMessage
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, err
	}
	return v, nil
}

func (t *lspTransport) answerServerRequest(method string, id, params json.RawMessage) error {
	reply := object{"id": id}
	switch method {
	case "workspace/workspaceFolders":
		reply["result"] = []object{t.workspace}
	case "workspace/configuration":
		var p struct{ Items []json.RawMessage }
		_ = json.Unmarshal(params, &p)
		reply["result"] = make([]any, len(p.Items))
	case "workspace/applyEdit":
		reply["result"] = object{"applied": false, "failureReason": "This client provides read-only language queries."}
	case "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create", "workspace/semanticTokens/refresh", "workspace/inlayHint/refresh", "workspace/diagnostic/refresh":
		reply["result"] = nil
	default:
		reply["error"] = object{"code": -32601, "message": "Unsupported client method"}
	}
	return t.write(reply)
}

func (t *lspTransport) request(id int, method string, params any) (json.RawMessage, error) {
	if err := t.write(object{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		msg, err := t.frame()
		if err != nil {
			return nil, err
		}
		if m, ok := msg["method"]; ok {
			if incomingID, ok := msg["id"]; ok {
				var name string
				if json.Unmarshal(m, &name) != nil {
					return nil, errors.New("invalid LSP method")
				}
				if err := t.answerServerRequest(name, incomingID, msg["params"]); err != nil {
					return nil, err
				}
			}
			continue
		}
		if string(msg["id"]) != strconv.Itoa(id) {
			continue
		}
		if e := msg["error"]; len(e) > 0 && string(e) != "null" {
			var rpc struct {
				Code    int
				Message string
			}
			if err := json.Unmarshal(e, &rpc); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("%s: %s (%d)", method, rpc.Message, rpc.Code)
		}
		if result, ok := msg["result"]; ok {
			return result, nil
		}
		return nil, errors.New("language server returned no result")
	}
}

func runLanguageQuery(ctx context.Context, cmd *exec.Cmd, dir, file, language, source, method string, params object) (json.RawMessage, error) {
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { in.Close(); out.Close() })
	graceful := false
	defer func() {
		in.Close()
		out.Close()
		if !graceful {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		stop()
	}()
	uri := localFileURI(dir)
	workspace := object{"uri": uri, "name": filepath.Base(dir)}
	t := lspTransport{in, bufio.NewReader(out), workspace}
	caps := object{"workspace": object{"workspaceFolders": true}, "general": object{"positionEncodings": []string{"utf-16"}}}
	init := object{"processId": os.Getpid(), "rootUri": uri, "workspaceFolders": []object{workspace}, "capabilities": caps}
	if strings.HasPrefix(language, "typescript") || strings.HasPrefix(language, "javascript") {
		init["initializationOptions"] = object{"tsserver": object{"useSyntaxServer": "never"}, "disableAutomaticTypingAcquisition": true}
	}
	if _, err = t.request(1, "initialize", init); err != nil {
		return nil, err
	}
	if err = t.write(object{"method": "initialized", "params": object{}}); err != nil {
		return nil, err
	}
	if err = t.write(object{"method": "textDocument/didOpen", "params": object{"textDocument": object{"uri": localFileURI(file), "languageId": language, "version": 1, "text": source}}}); err != nil {
		return nil, err
	}
	id := 2
	var result json.RawMessage
	if strings.HasPrefix(method, "callHierarchy/") {
		prepared, e := t.request(id, "textDocument/prepareCallHierarchy", params)
		if e != nil {
			return nil, e
		}
		var items, edges []json.RawMessage
		if err = json.Unmarshal(prepared, &items); err != nil {
			return nil, err
		}
		edges = make([]json.RawMessage, 0)
		for _, item := range items {
			id++
			part, e := t.request(id, method, object{"item": item})
			if e != nil {
				return nil, e
			}
			var list []json.RawMessage
			if e = json.Unmarshal(part, &list); e != nil {
				return nil, e
			}
			edges = append(edges, list...)
		}
		result, err = json.Marshal(edges)
	} else {
		result, err = t.request(id, method, params)
	}
	if err != nil {
		return nil, err
	}
	if _, err = t.request(id+1, "shutdown", nil); err == nil {
		graceful = t.write(object{"method": "exit"}) == nil
	}
	return result, nil
}

func (s *server) lspTool(a args) (string, error) {
	op := a.str("operation")
	method, ok := lspMethods[op]
	if !ok {
		return "", fmt.Errorf("Unknown LSP operation: %s", op)
	}
	name, err := s.relative(a.str("filePath"))
	if err != nil {
		return "", err
	}
	ext := strings.ToLower(filepath.Ext(name))
	spec, ok := languageServerFor(ext)
	if !ok {
		return "", fmt.Errorf("No LSP server available for this file type (%s). Use grep/read instead.", ext)
	}
	source, err := readText(s.root, name)
	if err != nil {
		return "", err
	}
	file, err := filepath.EvalSymlinks(filepath.Join(s.path, filepath.FromSlash(name)))
	if err != nil {
		return "", err
	}
	if _, err = s.relative(file); err != nil {
		return "", err
	}
	params := object{"textDocument": object{"uri": localFileURI(file)}}
	switch op {
	case "workspaceSymbol":
		params = object{"query": a.str("query")}
	case "documentSymbol":
	default:
		line, col := a.num("line", 1), a.num("character", 1)
		if line < 1 || col < 1 {
			return "", errors.New("line and character must be one-based positive integers")
		}
		params["position"] = object{"line": line - 1, "character": col - 1}
		if op == "findReferences" {
			params["context"] = object{"includeDeclaration": true}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd, err := spec.command(ctx)
	if err != nil {
		return "", err
	}
	switch spec.language {
	case "go":
		cmd.Env = append(os.Environ(), "GOPROXY=off")
	case "rust":
		cmd.Env = append(os.Environ(), "CARGO_NET_OFFLINE=true", "RUSTUP_AUTO_INSTALL=0")
	}
	var diagnostic lspDiagnostics
	cmd.Stderr = &diagnostic
	raw, err := runLanguageQuery(ctx, cmd, s.path, file, spec.language, source, method, params)
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s: %w", spec.program, ctx.Err())
		}
		if detail := strings.TrimSpace(diagnostic.buf.String()); detail != "" {
			return "", fmt.Errorf("%s: %w (%s)", spec.program, err, detail)
		}
		return "", fmt.Errorf("%s: %w", spec.program, err)
	}
	var pretty bytes.Buffer
	if err = json.Indent(&pretty, raw, "", "  "); err != nil {
		return "", err
	}
	return pretty.String(), nil
}
